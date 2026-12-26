---
status: active
topic: telemetry-settlement-contention
subject: lock-and-ownership-oracle
---

# lock-and-ownership-oracle 任务评审

## Round 1 — 2026-12-19

### 📋 任务评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **TSC-T1-R1-F1（P2）未发布清单用例放过已计入 Token 被清零。**
  - 触发与风险。Codex rollout 在已接受的清单中发布失败时，同线程仍有一笔已计入的 OTel 用量和一笔待结算观测。若结算把旧行的输入从 13 改为 0，同时保留事件键和结算结果，已记录的用量会减少，测试仍通过。
  - 依据。现有断言在该轮只查返回值、`otel:1` 事件键和第二笔观测仍为 `pending`。清零变异下该用例和任务命令中的两个相关 usage 用例均通过。隔离对照加入旧键下输入 13、输出 7 的断言后，原产品实现通过，变异触发 `--- FAIL`。任务要求在旧版复现已有贡献保留。见 `internal/store/telemetry_ownership_test.go:308`、`internal/store/telemetry_ownership_test.go:325`、`docs/topics/telemetry-settlement-contention/tasks.md:32`。
  - 建议修复。在清单未完成及下一次收敛时，断言原观察键到事件键的关联仍在，逐列比对原 Token，并继续断言待结算观测未提前入账。
  - 处置：OPEN

#### 建议改进

- **TSC-T1-R1-F2（P3）旧版 EXISTS 测试未隔离已存的 `jsonl_owned` 证据。**
  - 触发与风险。旧版只凭同号检查点把首笔 Codex 观测标为 `jsonl_owned`。同一路径后来被复用并重写为另一个会话号，本线程已无匹配检查点或直接事实。此时再来一笔满足等待期的同线程观测，旧版只靠已存的 `jsonl_owned` 判定。漏掉该 EXISTS 分支会把第二笔改投 OTel，旧头查询对照无法发现这个差异。来源发布可在同一路径上覆盖会话号。见 `internal/usage/usage.go:2036`、`internal/store/telemetry.go:484`、`internal/store/telemetry.go:486`。
  - 依据。禁用第三个 EXISTS 后，任务定向命令仍通过，16 个顶层用例、含子用例 30 项。隔离对照先让检查点产生旧归属，再改写检查点并添加第二笔。原产品实现返回 `Retracted=1` 且无 OTel 事件，变异返回 `Owned=1, Restored=1` 并触发 `--- FAIL`。现有表驱动在两轮间保留输入，首轮结束后没有引入这种旧状态与新观测的组合。见 `internal/store/telemetry_ownership_test.go:237`、`internal/store/telemetry_ownership_test.go:288`。
  - 建议修复。增加独立旧头场景，固定首轮归属、检查点改写、后续观测及账本结果，标明组合装配以任务 3 的逐笔规则为准。
  - 处置：OPEN

#### 优点

- 旧版表驱动覆盖重复、NULL、空串、精确大小写、小写 `otel:` 前缀、已保存线程、压缩文件名、客户端事实和孤儿事实。等额接管在写入事务内、提交后及重入时核对唯一事件和八列 Token。有证更正与来源删除分用例核对。
- 仅检查点用例精确限定两个账本结果，并注明任务 3 删除旧版分支。实跑旧行为时，观察键为 `bdd8a4b3f78ee5e92b1f15f7f92db0cf7ad3c389822c172d62b1cd1ab1edd5b1`。原事件为该键加 `otel:` 前缀，贡献关联 1 条，八列 input、cached_input、output、cache_read、cache_creation、cache_write、cache_write_5m、cache_write_1h 依次为 `13,3,7,0,0,2,0,0`。出现检查点后没有替代事件键，事件和关联均为 0，八列净计量均为 0。保留分支要求原键、原八列、原归属和标记。见 `internal/telemetry/ownership_test.go:297`、`internal/telemetry/ownership_test.go:356`。
- 新用例采用固定业务时刻、隔离状态目录和 HOME。写者探针在真实查询关闭时同步执行，取消发生在用量事件写入成功后，均无需 sleep。旧读快照返回扩展码 517，正常预留事务中的写者探针返回普通码 5，释放后外部写入成功。见 `internal/store/telemetry_settle_lock_test.go:152`、`internal/store/telemetry_settle_lock_test.go:200`。

#### 总结

- 评审者与方法。Codex harness 全新冷上下文，GPT-6.2 Sol / high，与 GPT-6.3 Astra 实现会话独立。逐条对照任务及源码，执行隔离 SQLite 夹具、定向竞态检查和独立源码 overlay 变异。
- Reviewed state：`t3/telemetry-settlement-contention`，HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`，`git diff HEAD | git hash-object --stdin` 为 `106e0f960eb9190059b5b928a7e7727dc615c814`。结束复核退出 0，范围为指定三个测试文件。
- `scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run 'Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'` 退出 0，16 个顶层用例，含子用例 30 项通过。
- `scripts/run-go-test.sh ./internal/telemetry` 退出 0，54 个顶层用例，含子用例 70 项通过。
- `scripts/run-go-test.sh ./internal/store -race -count=3 -timeout=20m -run '^TestI3(Ownership(LegacyEvidence|LegacyUnpublishedRollout|OrphanSourceRemoved)|Deferred(SnapshotAndReservedWriter|CancelDuringSettlement))$'` 退出 0，410.123 秒，三轮各 5 个顶层用例，合计 15 个顶层用例、含子用例 57 项通过。
- `scripts/run-go-test.sh -overlay <旧头测试文件清单> ./internal/telemetry -run '^TestLateRolloutFileRetractsOnTheNextSettle$'` 退出 0，1 个用例通过。overlay 使用 HEAD 原始测试文件，产品源码为 HEAD。
- `gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go`、`go vet -mod=vendor ./internal/store ./internal/telemetry`、`git diff --check HEAD` 均退出 0，格式检查无输出。
- 独立变异均通过 `scripts/run-go-test.sh -overlay <清单>` 执行。四项由候选测试击杀，均退出 1 并出现以下 `--- FAIL`：
  - 直接事实 EXISTS 去掉 Codex 客户端限制，`./internal/store -run '^TestI3OwnershipLegacyEvidence$/^claudeFact$'`。
  - 忽略已保存的规范线程，`./internal/store -run '^TestI3OwnershipLegacyEvidence$/^saved$'`。
  - 取消错误改为只保留文本，`./internal/store -run '^TestI3DeferredCancelDuringSettlement$'`。
  - 将已删除的孤儿来源继续判为身份未就绪，`./internal/store -run '^TestI3OwnershipOrphanSourceRemoved$'`。
- 两项变异在候选测试中存活，均退出 0。未发布清单清零变异运行 `./internal/store ./internal/usage -run 'Test(I3OwnershipLegacyUnpublishedRollout|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'`，3 个用例通过。禁用旧 `jsonl_owned` EXISTS 变异运行任务的三包定向命令，含子用例 30 项通过。用测试 overlay 增加隔离对照后，原产品实现下两项均过，分别注入上述变异后各退出 1 并产生 `--- FAIL`。对照选择为 `./internal/store -run '^Test(I3OwnershipLegacyUnpublishedRollout|ReviewLegacyJSONLOwnershipAfterCheckpointRewrite)$'`，变异分别只选对应测试。
- 本轮范围为旧版对照和三个测试文件。T1/T2 组合逐笔验收、实际扫描发布对照、性能量测、全库 Go 与 Xcode 套件未执行。完成门禁未查询。

## Round 2 — 2026-12-19

### 📋 任务评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **TSC-T1-R2-F1（P2）生产路径的锁探针漏掉首个数据库快照。** `internal/store/telemetry_settle_lock_test.go:152`、`internal/store/telemetry_settle_lock_test.go:186` 的探针靠完整 SQL 片段定位清单最大时间查询。真实事务此前已经调用 `PreserveSourceCoverage` 并建立读快照，见 `internal/store/telemetry.go:440`、`internal/store/source_coverage.go:19`。若重构时把覆盖读取提前到同一 deferred 事务预留写者之前，独立扫描写者可在该窗口提交，结算随后返回 517。将覆盖读取精确移入预留前的变异通过候选的 4 个锁用例。把隔离对照的探针放到最早的覆盖查询后，原实现返回探针码 5 并完成结算，变异允许外部提交，再返回 `database is locked (517)`。另将 `max` 改为等价的 `MAX`，两个锁测试都在 `attempts=0` 处误报失败。建议用驱动截获事务内首个建立快照的读操作，避开连接设置查询，验证提交窗口、错误码与账本结果，避免固定后续查询的 SQL 拼写。
  - 处置：OPEN
- **TSC-T1-R2-F2（P2）旧归属 EXISTS 的线程隔离没有对照。** `internal/store/telemetry_ownership_test.go:352` 只为一个线程设置前次归属及后续观测。真实数据库会同时结算已归属 JSONL 的线程 A 和没有匹配来源的线程 B。若来源查询重构时丢失 `internal/store/telemetry.go:486` 的 `thread_id` 相关条件，A 的旧状态会压掉 B 应入账的用量。把第三个 EXISTS 的线程比较改成非空参数条件，三包定向验证仍通过全部 31 项。隔离对照先结算 A，再加入 B 的合格观测。原实现将 B 标为 `otel_owned` 并记一行，变异将 B 标为 `jsonl_owned`，账本无行。建议在旧头对照中加入无匹配证据的第二个规范线程，核对 B 的观测、贡献及 Token 与 A 的既有状态，组合阶段按任务 3 的逐笔契约演进。
  - 处置：OPEN

#### 🟡 建议改进

- **TSC-T1-R2-F3（P3）清单时间与接收时间相等时的首次结算缺少断言。** `internal/telemetry/ownership_test.go:83` 的清单时间只落在接收之前和之后。同一时钟刻度内，遥测接收与库存捕获可记录同一时间。旧约定要求清单捕获严格晚于接收，见 `internal/store/telemetry.go:424`、`internal/store/telemetry.go:505`。将库存比较从 `<` 放宽为 `<=` 后，三包定向验证仍通过全部 31 项。用正常导入和 `AcceptInventory`、`FinishInventory` 制作同刻清单的隔离对照，原实现保持 `pending`，稍晚的清单完成后恰好入账一次。变异在同刻清单阶段即入账。建议在现有前后边界用例增加同刻和下一次结算的观测状态与账本断言。
  - 处置：OPEN

#### 🟢 优点

- 未发布清单、检查点改写及孤儿来源对照逐笔核对贡献关联、行数和八列 Token。等额接管分别在替代写入事务内、提交后与重入时验证净用量。旧不完整计数更正和来源删除有独立用例。
- 取消发生在真实计量行写入后，随后检查回滚、连接超时、独立写者及一次重试。deferred 对照在另一连接提交后得到扩展码 517，并验证已预留写者路径可阻止该窗口的独立写入。
- 检查点单独出现的旧头反例实跑取得观察键 `bdd8a4b3f78ee5e92b1f15f7f92db0cf7ad3c389822c172d62b1cd1ab1edd5b1`，原事件键为 `otel:` 加该观察键。原账本有 1 条事件和 1 条贡献，八列 input、cached_input、output、cache_read、cache_creation、cache_write、cache_write_5m、cache_write_1h 依次为 `13,3,7,0,0,2,0,0`。插入检查点后为 0 条事件、0 条贡献、无替代键，各列净计量均为 0。组合验收在任务 3 以逐观测替代与保留契约判定。

#### 📝 总结

- 评审方法为独立冷上下文复评。运行于 T3 Code 的 Codex harness，实际模型 GPT-6.2 Sol，档位 high。对照当前契约、测试与必要产品路径，执行隔离 SQLite 夹具和临时 Go overlay。
- Reviewed state 为 HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`，起始和最终 `git diff HEAD -- internal | git hash-object --stdin` 均为 `e69bc1da04fd315445e66a6e1de73f6e7fd77a81`。排除三个指定测试文件后的受跟踪差异检查退出 0，产品源码与 HEAD 一致。上轮评审文件已存在于未跟踪状态。
- 候选已关闭两条上轮发现。任务 1 的行为基准仍需覆盖首次读边界、旧证据线程隔离与清单同刻边界。锁探针还需允许语义等价的查询改写。任务 2 的 SQL 和索引应以行为对照验证，任务 3 的装配规则负责更新头部依赖的旧行为夹具。
- 本轮验证限于三个测试文件与旧头反例。未运行组合 A6、实际扫描发布性能量测或全库套件。完成门禁未查询。

#### 上轮发现处置

- **TSC-T1-R1-F1（P2）CLOSED。** 在未发布清单阶段把已计入事件的 input 从 13 写成 0 时，`TestI3OwnershipLegacyUnpublishedRollout` 于 `internal/store/telemetry_ownership_test.go:401` 失败，报 `[0 3 7 0 0 2 0 0]`，期望 `[13 3 7 0 0 2 0 0]`。同一断言同时验证观察键与贡献事件键。
- **TSC-T1-R1-F2（P3）CLOSED。** 对第三个 EXISTS 加 `AND 0` 后，`TestI3OwnershipLegacyCheckpointRewrite` 于 `internal/store/telemetry_ownership_test.go:377` 失败。首轮归属后改写检查点，第二笔的结果漂移为 `Owned=1, Restored=1`，原预期为 `Retracted=1`。新发现 F2 涉及另一线程的隔离。

#### 执行命令与结果

下列命令在各自临时 HOME、状态目录和日志目录执行。通过数按顶层 / 含子用例计。`<overlay>` 代表对应临时映射。

```sh
review_selection='Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run "$review_selection"
scripts/run-go-test.sh ./internal/telemetry
scripts/run-go-test.sh -overlay <overlay> ./internal/telemetry -run '^TestLateRolloutFileRetractsOnTheNextSettle$'
```

- 三包定向验证退出 0，17 / 31 项通过。
- `internal/telemetry` 整包退出 0，54 / 70 项通过。
- 旧头对照退出 0，1 / 1 项通过。overlay 将 `internal/telemetry/ownership_test.go` 替换为 HEAD 版本。
- `gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go` 退出 0，未列出文件。`git diff --check HEAD` 退出 0。`git diff HEAD -- internal | git hash-object --stdin` 退出 0，得到上述指纹。最终差异和工作树状态检查确认受跟踪修改均属三个指定测试文件。

#### 变异与隔离对照

下表各命令均加前缀 `scripts/run-go-test.sh -overlay <overlay>`。退出 1 的条目均产生所列 `--- FAIL:`，编译通过。等价 SQL 对照的失败属于误报。

| 变异 | 命令参数 | 退出码及结果 |
| --- | --- | --- |
| 未发布阶段清零保留事件的 input | `./internal/store ./internal/usage -run 'Test(I3OwnershipLegacyUnpublishedRollout\|UnreadableRolloutBlocksOnlyNewOTelOwnership\|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'` | 1，`--- FAIL: TestI3OwnershipLegacyUnpublishedRollout`，usage 通过 2 / 2 |
| 禁用旧归属 EXISTS | `./internal/store -run '^TestI3OwnershipLegacyCheckpointRewrite$'` | 1，`--- FAIL: TestI3OwnershipLegacyCheckpointRewrite`，通过 0 |
| 忽略未发布来源限制 | `./internal/store -run '^TestI3OwnershipLegacyUnpublishedRollout$'` | 1，`--- FAIL: TestI3OwnershipLegacyUnpublishedRollout`，通过 0 |
| 覆盖读取移到预留写者之前 | `./internal/store -run '^Test(SettleTelemetry\|I3Deferred)'` | 0，存活，4 / 4 通过 |
| 将清单查询的 `max` 改为等价的 `MAX` | `./internal/store -run '^Test(SettleTelemetryReservesWriterBeforeReading\|I3DeferredSnapshotAndReservedWriter)$'` | 1，`--- FAIL: TestSettleTelemetryReservesWriterBeforeReading`、`--- FAIL: TestI3DeferredSnapshotAndReservedWriter`，通过 0 |
| 取消旧归属 EXISTS 的线程相关条件 | `./internal/store ./internal/telemetry ./internal/usage -run "$review_selection"` | 0，存活，17 / 31 通过 |
| 清单同刻也准入 | `./internal/store ./internal/telemetry ./internal/usage -run "$review_selection"` | 0，存活，17 / 31 通过 |

以下补充夹具仅存在于临时 overlay。每项用原实现与对应产品变异各执行一次。

| 隔离对照命令参数 | 原实现 | 产品变异 |
| --- | --- | --- |
| `./internal/store -run '^TestReviewFirstSettlementSnapshot$'` | 0，1 / 1 通过 | 1，`--- FAIL: TestReviewFirstSettlementSnapshot`，通过 0，外部成功提交且结算返回 517 |
| `./internal/store -run '^TestReviewOtherThreadAfterLegacyOwner$'` | 0，1 / 1 通过 | 1，`--- FAIL: TestReviewOtherThreadAfterLegacyOwner`，通过 0，B 变为 `jsonl_owned` 且未入账 |
| `./internal/telemetry -run '^TestReviewInventoryMustBeAfterReceipt$'` | 0，1 / 1 通过 | 1，`--- FAIL: TestReviewInventoryMustBeAfterReceipt`，通过 0，同刻提前记入一条 OTel 贡献 |

## Round 3 — 2026-12-20

### 📋 任务评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **TSC-T1-R3-F1（P2）现有锁用例允许将来源证据读取移出写者预留事务。** [锁探针的生效范围](../../../../internal/store/telemetry_settle_lock_test.go#L44)只覆盖连接进入事务后的查询，[来源证据加载](../../../../internal/store/telemetry.go#L461)则必须与写者预留和归属更新共用快照。将 `readTelemetrySourceThreads` 提前到 `s.DB` 上、再开始写事务后，现有 store 用例退出 0，通过 16 / 37。隔离对照让第二条 WAL 连接在来源读取后提交父会话的 JSONL 事实及指向同一子线程的检查点。原实现在该窗口让第二写者收到扩展码 5，只留下本次 OTel 贡献。变异允许外部提交，随后仍用先前读取的来源集合结算。同一执行留下两条相同计量行，input、cached input、output、cache write 从 `13/3/7/2` 变成合计 `26/6/14/4`。建议在第一次读取实际来源证据时让另一连接尝试提交，逐笔断言外部提交结果、事件键和 Token，并覆盖把该查询移到写事务外的变异。
  - 处置：OPEN

#### 🟡 建议改进

- **TSC-T1-R3-F2（P3）无快照的事务内读会被当成预留顺序退化。** [锁探针](../../../../internal/store/telemetry_settle_lock_test.go#L61)把第一条非 `PRAGMA` 查询当成快照。若任务 2 的共用事务入口先做只计算常量的 SQLite 连接探测，例如 `SELECT 1`，再预留写者、读取账本，两个锁测试均失败。独立 WAL 对照在 `SELECT 1` 与预留之间提交了外部写入，预留和提交均成功。结算变异本身也成功记入一笔。建议以读取持久数据后建立快照的边界触发竞争，允许不建立快照的事务准备语句，并保留扩展码 5 和 517 的正反对照。
  - 处置：OPEN

#### 🟢 优点

- 上轮三个变异均由候选用例捕获。旧归属用例让同轮的线程 B 独立入账并检查贡献键和八列 Token。同刻库存用例检查 `pending`、零贡献及下一次合格清单后的恰好一次入账。
- 账本、库存、关联与锁探针组合对照捕获了错用较早库存、把逐观测贡献关联降成按线程关联、未关联来源事实和过早恢复覆盖。谓词调整并指定已有索引，以及用同一事务把 EXISTS 拆成两次读取，均保留了测试结果。
- 新增并发夹具通过实际读/写或 SQLite BUSY 回调触发，结算时点使用固定 UTC 时间。正预算用例使用 SQLite 配置的 5000 ms，并在实际 BUSY 回调同步提交竞争写者。既有取消用例保留 100 ms 上下文期限、2 s 经过时间上界，在严重调度停顿下仍有理论上的误报可能。三轮 race 无失败或竞态报告。

#### 📝 总结

- 独立冷会话复评，运行于 T3 Code / Codex，实际模型 `gpt-6.2-sol`，档位 `high`。候选 HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`，初始及最终 `git diff HEAD -- internal | git hash-object --stdin` 均为 `6df9425da63458c8315963dbb9e8eabf61a5d79a`。受跟踪差异仅有指定的三个测试文件（+914/−18），产品源码与 HEAD 一致。已有未跟踪评审历史用于核对上轮。
- 两条新发现分别涉及任务 2 可带入的并发归属回归和等价准备查询误报。验证限于任务 1 旧头行为、合成私有 WAL 连接及独立抽样。组合 A6、性能和真实安装验收未执行。门禁为委托要求的草稿状态，未查询或写入 CEv1。

#### 上轮发现处置

- **TSC-T1-R2-F1（P2）CLOSED。** 将实际覆盖读取提前到预留之前，外部写者提交成功，结算返回 517，两个读锁断言和正预算用例失败。等价 `MAX` 通过两个锁用例。事务外来源读取与无快照准备语句分别见本轮 F1、F2。
- **TSC-T1-R2-F2（P2）CLOSED。** 移除第三个 EXISTS 的线程相关条件后，`TestI3OwnershipLegacyCheckpointRewrite` 失败，原应计入 OTel 的线程 B 被旧 JSONL 归属压掉。用例还核对线程 A 保留旧归属。
- **TSC-T1-R2-F3（P3）CLOSED。** 库存比较从 `<` 改为 `<=` 后，同刻阶段提前入账，`TestI3OwnershipInventoryBoundary` 及四个 telemetry 套用同刻前置场景的用例失败。
- **R1 已关闭项保持关闭。** R2 已验证 `TSC-T1-R1-F1` 未发布阶段的既有事件及八列 Token，和 `TSC-T1-R1-F2` 检查点改写后的旧归属正样本。本轮核对相应断言仍在，并对线程隔离另作变异验证。

#### 执行命令与结果

每条 Go 命令均经仓库包装器，使用独立临时 HOME、状态、XDG 与日志目录。通过数为顶层 / 含子用例。

```sh
task_selection='Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run "$task_selection"
scripts/run-go-test.sh ./internal/telemetry
scripts/run-go-test.sh -race -count=3 ./internal/store ./internal/telemetry ./internal/usage -run '^TestI3' -timeout 30m
gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go
git diff --check HEAD
git diff HEAD -- internal | git hash-object --stdin
```

- 任务 1 三包定向退出 0，25 / 46 通过。
- `internal/telemetry` 整包退出 0，54 / 70 通过。
- 三轮 race 退出 0，合计 54 / 117 通过。store 为 42 / 105（1102.775 秒），telemetry 为 12 / 12（120.054 秒），usage 无匹配用例。
- `gofmt -l` 退出 0，无输出。`git diff --check HEAD` 退出 0。最终候选指纹及差异范围复核退出 0。
- 旧头 `TestLateRolloutFileRetractsOnTheNextSettle` 退出 0，1 / 1 通过。任务 1 定向中的检查点旧头反例记录到原观察键 `bdd8a4b3f78ee5e92b1f15f7f92db0cf7ad3c389822c172d62b1cd1ab1edd5b1`。原计量事件键为 `otel:` 加该观察键。出现单独检查点后，原来的一条贡献和事件均消失，无替代键，八列 Token 从 `[13,3,7,0,0,2,0,0]` 变成全零。该结果仅是历史反例。

#### 变异清单及结果

下表各命令的完整前缀均为 `scripts/run-go-test.sh -overlay "$overlay"`。`三包` 指上面的三个包和 `-run "$task_selection"`。`锁读` 指 `./internal/store -run '^Test(SettleTelemetryReservesWriterBeforeReading|I3DeferredSnapshotAndReservedWriter)$'`。`双包定向` 指 `./internal/store ./internal/telemetry -run '^Test(I3|SettleTelemetry|BackgroundConversation|RebuildLoss|LateRollout)'`。8 个行为变异中 7 个被捕获、1 个逃逸。4 个等价对照中 3 个通过、1 个误报。行为变异的击杀都观察到 `--- FAIL:`，编译失败数为 0。

| 变异或对照 | 命令其余参数 | 退出码及通过数 | 观察 |
| --- | --- | --- | --- |
| 实际覆盖读取提前到写者预留前 | `./internal/store -run '^Test(SettleTelemetry\|I3Deferred)'` | 1，3 / 3 | `TestSettleTelemetryReservesWriterBeforeReading`、`TestI3DeferredSnapshotAndReservedWriter`、`TestI3DeferredWriterBudget` 失败，结算报 517 |
| 旧归属 EXISTS 忽略线程关联 | 三包 | 1，22 / 43 | `TestI3OwnershipLegacyCheckpointRewrite`、`TestI3OwnershipLateEvidenceWhilePending`、`TestI3OwnershipSessionIsolation` 失败 |
| 清单捕获等于接收时间也准入 | 三包 | 1，20 / 41 | `TestI3OwnershipInventoryBoundary` 与四个依赖同刻场景的 telemetry 测试失败 |
| `max` 改为 `MAX` | 锁读 | 0，2 / 2 | 等价对照通过 |
| 同一 EXISTS 调整谓词顺序并指定 `usage_events_source` | 三包 | 0，25 / 46 | 等价对照通过 |
| 同一事务内拆分事实和检查点/旧归属 EXISTS | 三包 | 0，25 / 46 | 等价对照通过 |
| 预留前增加无表读取的 `SELECT 1` | 锁读 | 1，0 / 0 | 两个锁用例误报，见 F2 |
| 来源事实 EXISTS 失去 `e.source_path=f.path` | `./internal/store -run '^TestI3Ownership'` | 1，8 / 28 | `LegacyEvidence/claudeUnassessed`、`IdentityAndReadmission` 失败 |
| 用最旧而非最新的有效库存时间 | 双包定向 | 1，17 / 38 | `TestI3OwnershipInventoryBoundary` 等用例检出应入账而未入账 |
| 恢复判定按线程匹配现有贡献 | 双包定向 | 1，21 / 42 | `TestI3OwnershipLegacyUnpublishedRollout`、`TestI3OwnershipInventoryBoundary` 检出新观测已转归属但没有事件 |
| 将覆盖恢复提前到写入前 | 三包 | 1，24 / 45 | `TestTelemetrySettlementAndRetractionPreserveCompletedFileCoverage` 检出已完成覆盖降为 `update_pending` |
| 来源读取移到预留事务外 | `./internal/store -run '^Test(I3\|SettleTelemetry)'` | 0，16 / 37 | 逃逸，见 F1 |
| 同一来源窗口变异 | `./internal/telemetry ./internal/usage -run "$task_selection"` | 0，9 / 9 | 检查任务 1 的其他包入口 |
| HEAD 版旧头晚到 rollout 测试 | `./internal/telemetry -run '^TestLateRolloutFileRetractsOnTheNextSettle$'` | 0，1 / 1 | 旧行为对照 |

补充隔离夹具仅通过 overlay 装入，使用相同包装器前缀。

| 验证 | 命令其余参数 | 退出码及通过数 |
| --- | --- | --- |
| 常量查询不钉住快照、原实现拒绝窗口的外部写与原实现恢复缺失的单条贡献 | `./internal/store -run '^TestReview'` | 0，3 / 3 |
| 来源读取移出预留，外部只提交检查点 | `./internal/store -run '^TestReviewSettlementSourceEvidenceInWriterSnapshot$'` | 1，0 / 0。第二写者提交成功，随后仍生成 OTel 贡献 |
| 来源竞争加入真实 JSONL 计量行，原实现及变异各一次 | 同上 | 原实现 0，1 / 1。变异 1，0 / 0，`--- FAIL: TestReviewSettlementSourceEvidenceInWriterSnapshot`，相同计量行数为 2 |
| 将逐观测缺失贡献匹配改为按线程匹配 | `./internal/store -run '^TestReviewPartialProjectionRebuildPreservesObservationIdentity$'` | 1，0 / 0。补充确认只剩 1 条事件，候选已捕获该变异 |

第一次来源窗口夹具匹配到了来源查询和孤儿查询两个位置。`./internal/store -run '^TestReview'` 原实现的该次隔离运行退出 1，2 / 2 通过。对应变异的单项夹具退出 1，0 / 0，后一次尝试触发唯一键冲突。将探针缩到首次来源查询后重新取得上表对照。前两次结果没有用于判定。

本轮使用独立选点的有限变异和 WAL 对照，未重跑实现者的 140 项清单。临时 overlay、测试状态和日志已清理。

## Round 4 — 2026-12-20

### 📋 任务评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **TSC-T1-R4-F1（P2）直接 `session_id` 来源证据读取移出写者预留事务时变异逃逸，会造成同一次执行重复计量。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:374-418`（`TestI3DeferredSourcePublicationBeforeReservation`），对应生产路径 `internal/store/telemetry.go:481-484`。
  - 触发与风险。任务 2 的核心优化对象正是 `telemetry.go:481-483` 按 `session_id` 查询 `usage_events` 与 `usage_source_files` 的直接 `EXISTS`。真实 Codex 来源存在仅凭 `session_id` 匹配、而不经过 `usage_source_files.thread_id` 或规范 rollout 文件名匹配的情形：`internal/ingest/codex_rollout.go:63-66` 明确支持仅携带 `payload.session_id` 的旧记录与非 UUID 会计标识；`internal/usage/usage.go:2343` 仅在首次 `session_meta` 时记录 `state.thread`，同文件后续 `session_meta` 切换 `state.session` 时不更新 `thread_id`。本轮新增的 `TestI3DeferredSourcePublicationBeforeReservation` 仅让 `publisher` 写入带 `thread_id=i3Thread` 的子线程检查点，从而依赖事务内的 `readTelemetrySourceThreads` 命中证据；当重构保留 `readTelemetrySourceThreads` 在写事务内，而仅将直接 `session_id` 证据 `EXISTS` 预查移至 `beginTelemetrySettlement` 之前（在 `s.DB` 上读取）时，并发发布的直接 `session_id` 事实不会被结算看到，导致同一次执行同时留下 `jsonl` 与 `otel:` 两条相同计量行，净 Token 翻倍。
  - 依据。将 `telemetry.go:481-483` 的直接 `session_id` `EXISTS` 移到 `beginTelemetrySettlement` 之前通过 `s.DB` 预查后，经 `scripts/run-go-test.sh -overlay <overlay> ./internal/store ./internal/telemetry -run '^Test(SettleTelemetry|I3|BackgroundConversation|JSONLConversation|LateJSONL|LateRollout|RebuildLoss)'` 验证，退出码 0，47 项全部通过（变异逃逸）。在独立隔离对照 `TestReviewDirectSessionEvidenceBeforeReservation` 中，`publisher` 持有写锁写入非规范路径 `plain.jsonl`（`thread_id=''`, `session_id=i3Thread`）及同 `session_id` 的 Codex `usage_events` 行并于 `onBusy` 提交：原实现退出码 0（1 项通过，保留 1 行计量、`[13 3 7 0 0 2 0 0]`）；注入该变异后退出码 1，`--- FAIL: TestReviewDirectSessionEvidenceBeforeReservation`，账本出现 `rows=2`、`net=[26 6 14 0 0 4 0 0]`。
  - 建议修复。在 `TestI3DeferredSourcePublicationBeforeReservation` 中增加直接 `session_id` 发布子用例（非规范路径、`usage_source_files.thread_id=''`、`session_id=i3Thread` 及对应 Codex `usage_events`），同样在 `onBusy` 同步提交，断言仅留 1 行 JSONL 计量、八列净 Token 为 `[13,3,7,0,0,2,0,0]`、无 OTel 贡献与会话标记，且重跑幂等。
  - 处置：OPEN

- **TSC-T1-R4-F2（P2）`probeSettlementWriter` 放宽预留前外部提交后，放过了先读建立快照、遇 `SQLITE_BUSY_SNAPSHOT (517)` 再回滚重试的违约实现。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:124-143`（`probeSettlementWriter`）、`internal/store/telemetry_settle_lock_test.go:156`、`internal/store/telemetry_settle_lock_test.go:235`。
  - 触发与风险。架构契约（`docs/topics/telemetry-settlement-contention/architecture.md:30`）明确禁止将写锁等待问题处理为给 `SQLITE_BUSY_SNAPSHOT (517)` 加重试，任务 1 也要求锁定“先预留写者再读”的锁行为。本轮为消除 R3-F2 误报，`probeSettlementWriter` 允许在首次遇到 `SQLITE_BUSY (5)` 之前发生任意次外部写入提交，但未检验驱动层是否触发过 `517` 或事务回滚重开。若后续改造在事务内先执行真实表读建立快照、撞上 `517` 后回滚并重开事务再预留写锁，现有全部锁测试都会误判通过。
  - 依据。在 `beginReservedWrite` 内于 `reserve` 之前插入真实表读 `SELECT count(*) FROM inventory_runs`，并在捕获 `coded.Code() == 517` 时回滚并重开事务重试，经 `scripts/run-go-test.sh -overlay <overlay> ./internal/store -run '^Test(SettleTelemetry|I3Deferred)'` 验证，退出码 0，全部 7 项锁用例通过（变异逃逸）。在独立隔离对照 `TestReviewNoBusySnapshotRetry` 中，仅在驱动层统计 `begins`、`rollbacks` 与 `SQLITE_BUSY_SNAPSHOT (517)` 次数（不依赖任何 SQL 文本）：原实现退出码 0；预留前加 `SELECT 1` 的 R3-F2 等价对照退出码 0（`begins=1, rollbacks=0, busy517=0`）；注入 517 重试变异后退出码 1，`--- FAIL: TestReviewNoBusySnapshotRetry`，报告 `begins=2 rollbacks=1 busy517=1`。
  - 建议修复。在 `settleDriver` 与 `probeSettlementWriter` 中基于驱动回调记录 `Begin`、`Rollback` 与 `SQLITE_BUSY_SNAPSHOT (517)` 计数，断言正常结算路径中 `busy517 == 0` 且未因快照失效回滚重开事务，同时继续允许不建立快照的事务准备语句（如 `SELECT 1`、`PRAGMA busy_timeout`）。
  - 处置：OPEN

#### 🟡 建议改进

- **TSC-T1-R4-F3（P3）未发布清单读取移出写者预留事务时变异逃逸，并发接受新清单可导致目标线程提前入账。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:374-418`，对应 `internal/store/telemetry_ownership.go:200` 与 `internal/store/telemetry.go:501`。
  - 触发与风险。正常扫描通过 `Store.AcceptInventory`（`internal/store/source_coverage.go:93`）切换 `domain_coverage_heads` 指向含未发布 rollout 的新清单。若后续拆分 `readTelemetrySourceThreads` 时将 `source_domain_checkpoints JOIN domain_coverage_heads` 移至 `beginTelemetrySettlement` 之前通过 `s.DB` 读取，并发提交的新未发布清单不会被结算看到，目标线程的 `pending` 观测会在未发布阻挡期内被提前晋升为 `otel_owned` 并写入 OTel 贡献。
  - 依据。将未发布清单查询提前至 `beginTelemetrySettlement` 之前在 `s.DB` 上读取后，经 `scripts/run-go-test.sh -overlay <overlay> ./internal/store ./internal/telemetry -run '^Test(SettleTelemetry|I3|BackgroundConversation|JSONLConversation|LateJSONL|LateRollout|RebuildLoss)'` 验证，退出码 0，47 项全部通过（变异逃逸）。在独立隔离对照 `TestReviewUnpublishedInventoryBeforeReservation` 中，`publisher` 持有写锁插入 `partial` 新清单头及目标 rollout 的失败检查点并在 `onBusy` 提交：原实现退出码 0（返回空变化，观测保持 `pending`，无 OTel 贡献）；注入该变异后退出码 1，`--- FAIL: TestReviewUnpublishedInventoryBeforeReservation`，返回 `Owned:1 Restored:1 Changed:true`。
  - 建议修复。在 `TestI3DeferredSourcePublicationBeforeReservation` 中补充并发提交未发布清单头的子用例，断言在 `onBusy` 提交新清单后，结算返回空变化、目标观测仍为 `pending` 且账本无 OTel 贡献。
  - 处置：OPEN

#### 🟢 优点

- R3 遗留两项均已按目标真正关闭：`readTelemetrySourceThreads` 移出写者预留事务被 `TestI3DeferredSourcePublicationBeforeReservation` 稳定击杀；预留前加 `SELECT 1` 或 `PRAGMA busy_timeout` 等无快照准备语句均不再触发锁测试误报。
- `TestI3DeferredSourcePublicationBeforeReservation` 与 `probeSettlementWriter` 的判据均落在真实可观察结果上（计量行数、八列净 Token、归属状态与理由、贡献与会话标记数、真实 SQLite 扩展码 5 写锁拒绝），完全不依赖 SQL 文本或语句顺序，且采用 `publisher` 持锁 + `onBusy` 同步提交机制，无 `time.Sleep` 时序侥幸。
- 6 项等价改写对照（含 `SELECT 1`、`PRAGMA busy_timeout`、替换预留目标表、拆分 `EXISTS` 并调整谓词顺序与 `MAX`、`GROUP BY` 替换 `DISTINCT`、以及实际新增 `usage_source_files(session_id)` 非唯一索引）全部零误报通过。
- R1–R2 历史已关闭项（未发布清单保留 Token、旧归属线程隔离、事务内预留前真实快照读、清单同刻边界）以及 7 项新设计归属边界变异全部被击杀，无回退；`-count=3` 重复运行与两包整包测试均稳定通过，改动严格限定在任务 1 指定的三个测试文件内，无真实路径或真实数据泄漏。

#### 📝 总结

- 评审方法。独立冷上下文复评，运行于 T3 Code / Antigravity harness，实际模型为 Gemini 4 Neon，档位 High。对照 `docs/topics/telemetry-settlement-contention/{architecture,tasks}.md`、Round 1–3 评审记录与相关源码，通过 `scripts/run-go-test.sh` 执行小包整包验证、`-count=3` 稳定性复跑及临时 Go `-overlay` 变异/等价/隔离对照。
- Reviewed state。分支 `t3/telemetry-settlement-contention`，HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`，起始与结束的候选指纹 `git diff HEAD -- internal | git hash-object --stdin` 均为 `056d1f1294043aee8913128b2b676ed410d99c6b`。工作树受跟踪变更仅含 `internal/store/telemetry_ownership_test.go`、`internal/store/telemetry_settle_lock_test.go`、`internal/telemetry/ownership_test.go`（+986/−32），生产代码与 HEAD 一致。
- 评审范围限于任务 1 旧头行为基准与上述三个测试文件；未执行全库测试、长时间 `-race`、组合 A6 或真实语料性能量测。完成门禁按要求保持 `NOT_VERIFIED`，未查询或写入 CEv1。

#### 上轮发现处置

- **TSC-T1-R3-F1（P2）CLOSED。** 按 Round 3 写法将 `readTelemetrySourceThreads` 提前至 `beginTelemetrySettlement` 之前在 `s.DB` 上读取后，`TestI3DeferredSourcePublicationBeforeReservation` 失败（退出码 1，`--- FAIL: TestI3DeferredSourcePublicationBeforeReservation`，无编译失败）。本轮独立变异进一步暴露的直接 `session_id` `EXISTS` 与未发布清单读取移出事务缺口分别另立为 `TSC-T1-R4-F1` 与 `TSC-T1-R4-F3`。
- **TSC-T1-R3-F2（P3）CLOSED。** 在 `beginReservedWrite` 中 `conn.BeginTx` 后、`reserve` 前加入无快照常量查询 `SELECT 1` 后，7 项锁相关测试（含 `TestSettleTelemetryReservesWriterBeforeReading` 与 `TestI3DeferredSnapshotAndReservedWriter`）全部通过（退出码 0）。本轮放宽 `probeSettlementWriter` 引入的 517 回滚重试逃逸另立为 `TSC-T1-R4-F2`。
- **R1–R2 已关闭项无回退。** 抽查未发布阶段清零保留事件 `input_tokens`（R1-F1）、事务内预留前真实快照读（R2-F1）、旧归属第三个 `EXISTS` 去线程关联（R2-F2）与清单同刻放宽为 `<=`（R2-F3）四项历史变异，均退出码 1 并产生明确 `--- FAIL:`。

#### 执行命令与结果

以下 Go 命令均在独立临时 HOME、XDG 与日志目录中经仓库包装器执行：

```sh
git diff --stat HEAD
git diff --check HEAD
gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go
env GOCACHE=/private/tmp/agent-deck-go-build go vet -mod=vendor ./internal/store ./internal/telemetry
scripts/run-go-test.sh ./internal/store ./internal/telemetry
scripts/run-go-test.sh ./internal/store ./internal/telemetry -count=3 -run '^Test(I3|SettleTelemetry)'
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run 'Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
```

- `git diff --check HEAD`、`gofmt -l`（无输出）、`go vet -mod=vendor ./internal/store ./internal/telemetry` 均退出 0。
- `scripts/run-go-test.sh ./internal/store ./internal/telemetry` 退出 0，`internal/store`（120.496s）与 `internal/telemetry`（28.849s）整包通过（306 项顶层用例全部通过）。
- 稳定性重复跑 `scripts/run-go-test.sh ./internal/store ./internal/telemetry -count=3 -run '^Test(I3|SettleTelemetry)'` 退出 0，`internal/store`（38.387s）与 `internal/telemetry`（5.942s）三轮合计 63 个顶层用例无抖动。
- 任务 1 三包定向命令退出 0，26 个顶层用例全部通过（`internal/store` 17.323s、`internal/telemetry` 6.208s、`internal/usage` 7.400s）。`TestI3OwnershipCheckpointOnly` 实跑记录原观察键 `bdd8a4b3f78ee5e92b1f15f7f92db0cf7ad3c389822c172d62b1cd1ab1edd5b1`，原事件 `otel:` 加该键，八列净 Token 为 `[13,3,7,0,0,2,0,0]`；插入单独检查点后事件与贡献归零，八列净 Token 全为 0。
- HEAD 旧头对照 `scripts/run-go-test.sh -overlay <HEAD ownership_test.go> ./internal/telemetry -run '^TestLateRolloutFileRetractsOnTheNextSettle$'` 退出 0，1 项通过。

#### 变异清单及结果

下表命令前缀均为 `scripts/run-go-test.sh -overlay <overlay>`。`锁集` 指 `./internal/store -run '^Test(SettleTelemetry|I3Deferred)'`；`双包核心` 指 `./internal/store ./internal/telemetry -run '^Test(SettleTelemetry|I3|BackgroundConversation|JSONLConversation|LateJSONL|LateRollout|RebuildLoss)'`。共回放 20 个行为变异（含 R3-F1 与 4 项 R1–R2 回归、8 项锁行为变异、7 项归属结果变异）和 6 个等价对照：行为变异击杀 17 个（均见 `--- FAIL:` 且编译失败为 0）、存活 3 个（均为真实缺口，见 F1–F3）；等价对照全部 6 个通过（0 误报）。

| 类别与编号 | 变异或等价改写内容 | 命令其余参数 | 退出码及结果 |
| --- | --- | --- | --- |
| R3-F1 复核 | `readTelemetrySourceThreads` 移至 `beginTelemetrySettlement` 前（`s.DB`） | 锁集 | 1，击杀：`TestI3DeferredSourcePublicationBeforeReservation` |
| R1-F1 回归 | 未发布清单阻挡阶段将保留 OTel 事件 `input_tokens` 置 0 | `./internal/store -run '^TestI3OwnershipLegacyUnpublishedRollout$'` | 1，击杀：`TestI3OwnershipLegacyUnpublishedRollout` |
| R2-F1 回归 | 事务内预留前插入真实表读 `sqlite_master` 建立读快照 | 锁集 | 1，击杀：`TestSettleTelemetryReservesWriterBeforeReading` 等 4 项 |
| R2-F2 回归 | 旧归属第三个 `EXISTS` 移除 `thread_id = ?` 关联 | `./internal/store -run '^TestI3Ownership'` | 1，击杀：`TestI3OwnershipLegacyCheckpointRewrite` 等 3 项 |
| R2-F3 回归 | 清单捕获时间边界 `received_at < ?` 放宽为 `<=` | `./internal/store ./internal/telemetry -run '^Test(I3OwnershipInventoryBoundary\|BackgroundConversation\|I3OwnershipCheckpointOnly)$'` | 1，击杀：`TestI3OwnershipInventoryBoundary`、`TestI3OwnershipCheckpointOnly` |
| 锁变异 M1 | 仅将直接 `session_id` `EXISTS` 移至 `beginTelemetrySettlement` 前（`s.DB`） | 双包核心 | 0，**存活**（47 通过），见 `TSC-T1-R4-F1` |
| 锁变异 M2 | 将未发布清单查询移至 `beginTelemetrySettlement` 前（`s.DB`） | 双包核心 | 0，**存活**（47 通过），见 `TSC-T1-R4-F3` |
| 锁变异 M3a | 整事务先不预留、遇 517 回滚后改预留重试 | 锁集 | 1，击杀：`TestSettleTelemetryCancelsWriterWaitAndRestoresTimeout`、`TestI3DeferredWriterBudget`、`TestI3DeferredSourcePublicationBeforeReservation` |
| 锁变异 M3b | `beginReservedWrite` 内先读表建快照、遇 517 回滚重开事务重试 | 锁集 | 0，**存活**（7 通过），见 `TSC-T1-R4-F2` |
| 锁变异 M4 | `beginTelemetrySettlement` 去掉写锁预留改普通 `BeginTx` | 锁集 | 1，击杀：5 项锁用例 |
| 锁变异 M5 | `beginReservedWrite` 拿锁与释放均不恢复 `busy_timeout` | 锁集 | 1，击杀：`TestI3DeferredCancelDuringSettlement`、`TestI3DeferredWriterBudget` |
| 锁变异 M6 | 零 `busy_timeout` 预算下仍强制重试一次 | 锁集 | 1，击杀：`TestI3DeferredWriterBudget` |
| 锁变异 M7 | 预留等待省略 `PRAGMA busy_timeout=0` 导致无法快速取消 | 锁集 | 1，击杀：`TestSettleTelemetryCancelsWriterWaitAndRestoresTimeout` 等 3 项 |
| 归属变异 M8 | 等待期 `received_at <= ?` 改为严格 `<` | `./internal/telemetry -run '^TestBackgroundConversationSettlesOnceAndSurvivesRepeatedPasses$'` | 1，击杀：`TestBackgroundConversationSettlesOnceAndSurvivesRepeatedPasses` |
| 归属变异 M9 | `usage_source_files` 检查点 `otel:` 前缀改为不区分大小写 | `./internal/store -run '^TestI3OwnershipLegacyEvidence$'` | 1，击杀：`TestI3OwnershipLegacyEvidence/mixedPrefix` |
| 归属变异 M10 | `usage_events` 直接证据 `session_id` 改为不区分大小写 | `./internal/store -run '^TestI3OwnershipLegacyEvidence$'` | 1，击杀：`TestI3OwnershipLegacyEvidence/codexCase` |
| 归属变异 M11 | `retractIncompleteTelemetry` 遗漏 `input_tokens IS NULL` | `./internal/store -run '^TestI3OwnershipMixedStates$'` | 1，击杀：`TestI3OwnershipMixedStates` |
| 归属变异 M12 | `syncTelemetrySession` 撤回时无视 JSONL 事实删除 `usage_sessions` | `./internal/store -run '^TestI3OwnershipSessionIsolation$'` | 1，击杀：`TestI3OwnershipSessionIsolation` |
| 归属变异 M13 | `!ready` 时回滚而非提交已证实的撤回变更 | `./internal/store -run '^TestI3OwnershipLateEvidenceWhilePending$'` | 1，击杀：`TestI3OwnershipLateEvidenceWhilePending` |
| 归属变异 M14 | `ensureContributions` 写入 OTel 贡献时将 `cached_input_tokens` 写为 0 | `./internal/store ./internal/telemetry -run '^TestI3Ownership(EqualTakeover\|LegacyEvidence)$'` | 1，击杀：`TestI3OwnershipEqualTakeover` 及 14 项 `LegacyEvidence` 子用例 |
| 等价对照 E1（R3-F2） | 事务内预留前增加无快照常量查询 `SELECT 1` | 锁集 | 0，通过（7 / 7，无误报） |
| 等价对照 E2 | 事务内预留前增加 `PRAGMA busy_timeout` 查询 | 锁集 | 0，通过（7 / 7，无误报） |
| 等价对照 E3 | 写锁预留改用 `UPDATE inventory_runs SET state=state WHERE 0` | 锁集 | 0，通过（7 / 7，无误报） |
| 等价对照 E4 | `max` 改 `MAX`、拆开三个 `EXISTS` 并调整 `AND` 谓词顺序 | 双包核心 | 0，通过（47 / 47，无误报） |
| 等价对照 E5 | `SELECT DISTINCT thread_id` 改写为 `GROUP BY ... ORDER BY` | 双包核心 | 0，通过（47 / 47，无误报） |
| 等价对照 E6 | 实际创建 `usage_source_files(session_id)` 非唯一索引 | 双包核心 | 0，通过（47 / 47，无误报） |

以下补充隔离对照仅在临时 overlay 中运行（前缀同上，目标包 `./internal/store`）：

| 隔离对照用例 | 原实现 | 对应变异 / 等价改写 |
| --- | --- | --- |
| `TestReviewDirectSessionEvidenceBeforeReservation` | 0（1 通过） | 锁变异 M1：1，`--- FAIL`，账本 `rows=2 net=[26 6 14 0 0 4 0 0]` |
| `TestReviewUnpublishedInventoryBeforeReservation` | 0（1 通过） | 锁变异 M2：1，`--- FAIL`，提前返回 `Owned:1 Restored:1 Changed:true` |
| `TestReviewNoBusySnapshotRetry` | 0（1 通过） | 等价对照 E1（`SELECT 1`）：0（1 通过）；锁变异 M3b（517 重试）：1，`--- FAIL`，`begins=2 rollbacks=1 busy517=1` |

所有临时 overlay、隔离测试目录与日志均在运行后清理，未修改工作树内任何文件。

## Round 5 — 2026-12-20

### 📋 任务复评

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **TSC-T1-R5-F1（P2）`settlementAudit.observe` 直接以 `"EXPLAIN " + q` 调用 `a.inspect.Query`，对含分号的多语句 SQL 会在观测连接上真实执行后续语句，既导致合法多语句等价改写误报与锁超时，又使预留前多语句访问逃逸。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:94-125`（`settlementAudit.observe`）。
  - 触发与风险。仓库现行 SQLite 路径与测试已使用分号分隔的多语句 `ExecContext`（如 `internal/store/schema_probe.go:103`、`internal/store/store.go:235`、`internal/store/telemetry_settle_lock_test.go:585`）。`modernc.org/sqlite` 的 `Query` 会顺序执行整段多语句字符串：`"EXPLAIN " + q` 仅将 `EXPLAIN` 作用在第一条语句上，其后的语句会在独立连接 `a.inspect`（即 `base`）上**真实执行**，而非仅做字节码检查。这在类级判据中造成双向结构性缺口：
    1. **等价改写误报并触发跨连接锁冲突/副作用**：若后续优化将事务内两条连续写入合并为单次多语句 `tx.ExecContext`（如 `deleteContribution` 合并两条 `DELETE`），`a.inspect` 会在结算持写锁期间真实执行第二条 `DELETE`，触发 5 s `busy_timeout` 等待并报 `SQLITE_BUSY (5)` 误报失败。
    2. **预留前访问逃逸**：若预留前通过 `s.DB.ExecContext` 执行首句无 `Transaction` 操作码的多语句 SQL（如 `PRAGMA busy_timeout=5000; UPDATE telemetry_observations SET state=state WHERE 0` 返回 0 行，或 `SELECT 1; SELECT 1,2,3,4,5,6,7,8 FROM inventory_runs` 返回 8 列且第 2 列不为 `"Transaction"`），`observe` 读不到 `Transaction` 操作码便判 `!access`，完全放行且会在 `a.inspect` 上把第二条语句再执行一次。
  - 依据。
    - 等价改写 `E12`（将 `deleteContribution` 两条 `DELETE` 合并为单次 `tx.ExecContext`）运行 `TestI3DeferredSingleWriter` 退出码 1（耗时 10.44 s），两次报错 `telemetry_settle_lock_test.go:109: compile settlement probe: database is locked (5) (SQLITE_BUSY)`。
    - 绕行变异 `B6d`（在 `beginTelemetrySettlement` 之前执行 `s.DB.ExecContext(ctx, "PRAGMA busy_timeout=5000; UPDATE telemetry_observations SET state=state WHERE 0")`）与 `B6c`（在 `beginTelemetrySettlement` 之前执行 `s.DB.ExecContext(ctx, "SELECT 1; SELECT 1,2,3,4,5,6,7,8 FROM inventory_runs")`）运行锁测试套件均退出码 0（**逃逸**）。
    - 绕行变异 `B6a`（`tx.ExecContext(ctx, "SELECT 1; SELECT count(*) FROM inventory_runs")`）在 `TestI3DeferredSingleWriter` 报 `read SQLite program: sql: expected 1 destination arguments in Scan, not 8`，印证 `a.inspect.Query` 实际执行了第二条 `SELECT` 并返回了其 1 列结果集而非 `EXPLAIN` 8 列输出。
  - 建议修复。将观测连接 `a.inspect` 配置为 `PRAGMA query_only=ON`（杜绝观测探针产生任何写副作用），并在 `observe` 中按 SQLite 词法边界（跳过字符串字面量、引号标识符、`--`/`/* */` 注释及 `BEGIN ... END` 触发器体）把 `q` 拆分为单条语句后逐条执行 `EXPLAIN` 并汇总 `access`/`write` 标志，确保永不在观测连接上执行任何非 `EXPLAIN` 语句且不漏检后续语句。
  - 处置：OPEN

#### 🟡 建议改进

- **TSC-T1-R5-F2（P3）`settleConn.Prepare` 在 `audit == nil` 时跳过语句包装且 `settleStmt` 缺少 `afterRead` / `afterWrite` / `onBusy` 钩子，导致等价预编译改写触发锁用例误报。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:137-196`（`settleConn.Prepare`、`settleStmt`）。
  - 触发与风险。同包已有在写事务热循环中使用 `tx.PrepareContext` 的模式（`internal/store/source_coverage.go:204` `PrepareSourceCoverage`）。任务 2/3 若将 `beginReservedWrite` 的预留语句（避免 10 ms 重试循环重复编译）或结算内写入/读取改用 `tx.PrepareContext`，因 `TestI3DeferredWriterBudget`、`TestI3DeferredSourcePublicationBeforeReservation`、`TestI3DeferredUnpublishedBeforeReservation`、`TestI3DeferredCancelDuringSettlement`、`TestSettleTelemetryReservesWriterBeforeReading` 等用例均未启用 `d.audit`，`Prepare` 直接返回未包装的底层 `driver.Stmt`，导致 `onBusy`、`afterRead`、`afterWrite` 全部失活并误报失败。
  - 依据。等价改写 `E11`（仅将 `beginReservedWrite` 中 `tx.ExecContext(ctx, reserve)` 改为 `tx.PrepareContext(ctx, reserve)` 后执行）经锁测试集验证退出码 1，`TestI3DeferredWriterBudget`、`TestI3DeferredSourcePublicationBeforeReservation/parent`、`TestI3DeferredSourcePublicationBeforeReservation/direct` 与 `TestI3DeferredUnpublishedBeforeReservation` 共 4 项误报失败（`attempts=0` / `published=false`，均因 `onBusy` 未触发而等待 5 s `SQLITE_BUSY`）。
  - 建议修复。只要 `audit`、`afterRead`、`afterWrite`、`onBusy` 任一钩子非空即在 `Prepare` 中返回 `*settleStmt`，并将查询后处理（`observe` + `afterRead`）与执行后处理（`observe` + `afterWrite` + `onBusy`）抽为共用方法，由 `settleConn` 与 `settleStmt` 共同调用。
  - 处置：OPEN

- **TSC-T1-R5-F3（P3）`settlementAudit.observe` 构造 `EXPLAIN` 参数时丢弃 `driver.NamedValue.Name`，导致等价使用 `sql.Named` 命名参数时误报失败。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:99-103`（`settlementAudit.observe`）。
  - 触发与风险。当前 `internal/store/telemetry.go:481-483` 对同一 `thread` 重复绑定三次 `?`，任务 2 改写热点 SQL 时改用 `:t` + `sql.Named("t", thread)` 属于标准的 Go `database/sql` 等价改写。`observe` 将所有参数压平为 `params[i] = arg.Value`，丢失 `arg.Name`，使 `a.inspect.Query("EXPLAIN "+q, params...)` 报错失败。
  - 依据。等价改写 `E9`（仅将 `telemetry.go:481-483` 的三处 `?` 替换为 `:t` 并传入 `sql.Named("t", thread)`）运行锁测试集退出码 1，`TestI3DeferredSingleWriter` 误报失败：`telemetry_settle_lock_test.go:109: compile settlement probe: missing named argument "t"`。
  - 建议修复。在 `observe` 转发参数时，当 `arg.Name != ""` 保留 `sql.Named(arg.Name, arg.Value)`，否则传 `arg.Value`。
  - 处置：OPEN

- **TSC-T1-R5-F4（P3）`settlementAudit.observe` 仅在独立连接 `a.inspect` 上编译 `EXPLAIN`，导致事务内预留后使用连接局部 `TEMP TABLE` 批处理的等价改写误报失败。**
  - 位置：`internal/store/telemetry_settle_lock_test.go:79-111`（`settlementAudit.observe`）。
  - 触发与风险。AgentDeck 可写连接显式启用了内存临时存储（`internal/store/store.go:42` `_pragma=temp_store(2)`）。任务 2 针对 124+ 活跃线程消除逐线程 N+1 查询时，在已预留写锁的事务内创建连接局部 `TEMP TABLE` 暂存线程集合并 `JOIN` 查询是常见且不改变锁行为的等价优化。由于 `a.inspect` 是另一条独立连接，看不到 `c` 上创建的 `TEMP` 表，对后续 `DELETE`/`INSERT`/`SELECT` 执行 `EXPLAIN` 必然报 `no such table`。
  - 依据。等价改写 `E10`（在 `SettleTelemetry` 预留写锁之后执行 `CREATE TEMP TABLE IF NOT EXISTS _i3_tmp_threads(...)`、`DELETE` 与 `SELECT count(*)`）运行锁测试集退出码 1，`TestI3DeferredSingleWriter` 误报失败：`telemetry_settle_lock_test.go:109: compile settlement probe: SQL logic error: no such table: _i3_tmp_threads (1)`。独立探针 `TestReviewExtraProbes` 证实：当连接已持有预留写锁（`c.inTx && a.writer.Load() == c`）时，直接在该连接上执行 `EXPLAIN` 可正常编译连接局部 `TEMP` 表（返回 9 条指令），且对读取主库的 `TEMP TRIGGER` 仍能准确检出 `Transaction(p1=0, p2=0)`。
  - 建议修复。保持在未确认预留写者之前（`!c.inTx || a.writer.Load() != c`）一律在独立连接 `a.inspect` 上 `EXPLAIN`（不提前钉住快照）；一旦已进入且确认为预留写者连接（`c.inTx && a.writer.Load() == c`），在 `a.inspect` 编译遇到 `no such table`（或直接在该写者连接上）改用 `c.Conn` 编译 `EXPLAIN`（须绕过 `observe` 避免递归）。
  - 处置：OPEN

#### 🟢 优点

- Round 4 全部三项未关闭发现（`TSC-T1-R4-F1` 直接 `session_id` 来源预查前移、`TSC-T1-R4-F2` 事务内先读建快照遇 517 回滚重开、`TSC-T1-R4-F3` 未发布清单读取前移）均已由真实测试稳定击杀，且全部通过具体行为断言与类级审计双重覆盖。
- `settlementAudit` + `TestI3DeferredSingleWriter` 确立的类级判据方向正确：在 SQLite 3.53.2 上实测 20+ 种单语句形态，`EXPLAIN` 的 `Transaction(P1=0)` 操作码与真实 WAL 快照钉住（517）达到 100% 对应，包括子查询、CTE、递归 CTE、`sqlite_master`、`PRAGMA table_info`/`index_list`/`data_version`/`schema_version`/`user_version`、`pragma_table_info` 表值函数、`json_each`、`fts5` 虚表及触发器写入；同时正确豁免 `SELECT 1`、`PRAGMA busy_timeout`、`CREATE TEMP TABLE`。
- 本轮枚举结算路径全部读取并重做的 10 项读取前移变异（H1–H10）及 8 项常规绕行变异（换连接 `s.DB.Conn`、预编译 `s.DB.PrepareContext`/`tx.PrepareContext`、经 `ExecContext` 读表、事务内预留前读、拆分双事务、提交后读、`PRAGMA data_version` 预留前读）实现 **18/18 全数击杀**，且 7 项核心等价改写（`SELECT 1`、`PRAGMA busy_timeout`、谓词换序与 `MAX`、拆分 `EXISTS`、`GROUP BY ORDER BY`、新增 `usage_source_files(session_id)` 非唯一索引、更换预留目标表）以及预编译 `SELECT`/贡献 `INSERT` 均 **0 误报通过**。
- R1–R3 历史已关闭发现抽查无回退；新增用例 `-count=5` 稳定性复跑零抖动、无 `time.Sleep` 时序依赖；工作树改动严格限定在指定的三个测试文件，无真实路径或真实数据泄漏。

#### 📝 总结

- 评审方法。独立冷上下文只读复评，运行于 T3 Code / Antigravity harness，实际模型为 Gemini 4 Neon，档位 High。核对 `AGENTS.md`、`.agent-instructions/{project-rules,review-records}.md`、`docs/topics/telemetry-settlement-contention/{architecture,tasks}.md`、Round 1–4 历史评审记录及生产源码 `internal/store/{telemetry,telemetry_ownership,source_coverage,store}.go` 与 vendored `modernc.org/sqlite` 驱动实现；经 `scripts/run-go-test.sh` 执行小包整包验证、任务 1 三包定向命令、`-count=5` 稳定性复跑，以及隔离 `-overlay` 探针、变异和等价对照。
- Reviewed state。分支 `t3/telemetry-settlement-contention`，HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`，起始与结束的候选指纹 `git diff HEAD -- internal | git hash-object --stdin` 均为 `9e2ee0efbae700b5aec8f9f33b3ab61bb43cccc4`。受跟踪差异仅含 `internal/store/telemetry_ownership_test.go`、`internal/store/telemetry_settle_lock_test.go`、`internal/telemetry/ownership_test.go`（+1171/−32），生产代码与 HEAD 完全一致；未跟踪文件仅有已有历史评审记录 `docs/topics/telemetry-settlement-contention/reviews/lock-and-ownership-oracle.md`。
- 评审范围限于任务 1 锁与归属测试判据及上述三个测试文件；未跑全量套件、长时间 `-race`、组合 A6 或真实语料性能测试。完成门禁按委托保持 `NOT_VERIFIED`，未查询或写入 CEv1。

#### 上轮发现处置

- **TSC-T1-R4-F1（P2）CLOSED。** 按 Round 4 写法将 `internal/store/telemetry.go:481-483` 的直接 `session_id` `EXISTS` 预查移至 `beginTelemetrySettlement` 之前（`s.DB`）后，退出码 1（无编译失败），同时被 `TestI3DeferredSingleWriter`（`database access outside reserved writer: ... inTx=false write=false`）与 `TestI3DeferredSourcePublicationBeforeReservation/direct`（`rows=2 net=[26 6 14 0 0 4 0 0]`）双点击杀。
- **TSC-T1-R4-F2（P2）CLOSED。** 按 Round 4 写法在 `beginReservedWrite` 内于 `reserve` 之前插入 `SELECT count(*) FROM inventory_runs` 并在捕获 `517` 时回滚重开事务重试后，退出码 1（无编译失败），被 `TestI3DeferredSingleWriter` 击杀（同时报 `database access outside reserved writer: ... inTx=true write=false` 与 `begins=2 commits=1 rollbacks=1 busy517=1`）。
- **TSC-T1-R4-F3（P3）CLOSED。** 按 Round 4 写法将未发布清单查询（`source_domain_checkpoints JOIN domain_coverage_heads`）提前至 `beginTelemetrySettlement` 之前（`s.DB`）后，退出码 1（无编译失败），同时被 `TestI3DeferredSingleWriter`（`database access outside reserved writer: ... inTx=false write=false`）与 `TestI3DeferredUnpublishedBeforeReservation`（`unpublished head: {Owned:1 Retracted:0 Restored:1 Changed:true}`）双点击杀。
- **R1–R3 历史已关闭项抽查无回退。** 抽查未发布阶段清零保留事件 `input_tokens`（R1-F1）、旧归属第三个 `EXISTS` 移除 `thread_id` 关联（R2-F2）、清单边界 `<` 放宽为 `<=`（R2-F3）与 `readTelemetrySourceThreads` 整体前移至 `s.DB`（R3-F1）四项变异，均退出码 1 且产生明确 `--- FAIL:`，无编译失败。

#### 类级判据评估

1. **结算路径读取枚举与夹具覆盖核对。** 独立通读 `internal/store/{telemetry,telemetry_ownership,source_coverage}.go`，`SettleTelemetry` 主路径共含 20 处持久表读取/含读子查询写入：
   - `PreserveSourceCoverage` 2 处（R1 `sqlite_master` 检查、R2 `domain_coverage_heads JOIN inventory_runs` 完整头读取）及提交前恢复写 R20（`restoreCoverage` 内 `UPDATE ... EXISTS(domain_coverage_heads)`）；
   - `retractIncompleteTelemetry` 3 处（R3 不完整线程枚举、R4 观察键列表、R5 贡献关联 `EXISTS`）及 `deleteContribution` 子查询删除 R6；
   - 清单时间边界 1 处（R7 `max(i.captured_at)` 含 `source_domain_checkpoints` 子查询）；
   - 来源线程准备 4 处（R8 `telemetrySettleNeedsSources`、R9 `usage_source_files` 扫描含 `usage_events` 条件 `EXISTS`、R10 未发布检查点 `source_domain_checkpoints JOIN domain_coverage_heads`、R11 `orphanCodexFactPathsSQL` 递归 CTE）；
   - 重新准入 1 处（R12 `readmitTelemetry` `UPDATE ... WHERE IN (SELECT ...)`）；
   - 活跃线程与归属判定 3 处（R13 `DISTINCT thread_id`、R14 三分支 `EXISTS`、R15 `retractTelemetryThread` 观察键读取）；
   - 贡献补齐与会话同步 4 处（R16 `ensureContributions` 缺失贡献查询、R17 `syncTelemetrySession` 聚合+最新模型子查询、R18 JSONL 存在性 `EXISTS`、R19 `support_entry` 查询）。
   - 在 `TestI3DeferredSingleWriter` 夹具中，因同时构造了可晋升线程 `i3Thread`（观测 `'1'`）、有直接来源证据的撤回线程 `i3Other`（观测 `'2'`）及缺 `input_tokens` 的不完整观测 `'3'`，上述全部 19 处读路径（R1–R19）均真实执行（观测到 22 次纯读）；仅 `restoreCoverage` 的末段 `UPDATE`（R20）因夹具未插入 `domain_coverage_heads` 行而走 `noop`（该处为末段恢复写而非预留前读，不影响读取前移覆盖）。
2. **`EXPLAIN` 操作码与真实快照边界探针。** 独立探针 `TestReviewExplainProbes` 与 `TestReviewExtraProbes` 在 vendored SQLite 3.53.2 上对照了 `EXPLAIN` 输出与 WAL 升级 517 真实快照钉住：
   - 常量 `SELECT 1`、连接设置 `PRAGMA busy_timeout` / `busy_timeout=0` / `foreign_keys`、`CREATE TEMP TABLE`（`P1=1`）均不产生 `Transaction(P1=0)` 且均不钉住主库 WAL 快照。
   - 普通 `SELECT`、子查询、CTE、递归 CTE、`sqlite_master`、`PRAGMA table_info`/`index_list`/`data_version`/`schema_version`/`user_version`、`pragma_table_info` 表值函数、`json_each`、`fts5` 读均产生 `Transaction(P1=0, P2=0)` 且全部真实钉住 WAL 快照（触发 517）；`reserve`、`INSERT`（含触发器）、`fts5` 写均产生 `Transaction(P1=0, P2=1)`；在同连接上 `EXPLAIN` 读取主库的 `TEMP TRIGGER` 亦可检出 `Transaction(P1=0, P2=0)`。
   - **已检出的结构性缺口**（见本轮 F1–F4）：多语句 SQL 直接拼 `"EXPLAIN " + q` 会在 `a.inspect` 上真实执行后续语句（F1）；`Prepare` 包装遗漏非 `audit` 钩子（F2）；`NamedValue.Name` 丢失（F3）；跨连接 `a.inspect` 无法编译事务内连接局部 `TEMP` 表（F4）。
3. **作者自述已知边界评估。**
   - 依赖 vendored SQLite 3.53.2 的 `EXPLAIN` `Transaction(P1=0, P2>0)` 语义：在修复 F1/F3/F4 后，对任务 2 及之后的 SQL 改写、谓词调整、CTE/子查询重构与新增非唯一索引均稳定有效，可接受为已知测试边界。
   - 仅覆盖被包装连接池 `s.DB`：`openSettleFixture` 构造的 `&Store{DB: db}` 未暴露 `s.path`，且架构契约明确禁止第二连接参与判定；正常生产代码与任务 2/3 重构均通过 `s.DB` 访问，可接受为已知测试边界。

#### 执行命令与结果

以下 Go 命令均在独立临时 `HOME`、`XDG_*` 与日志目录中执行，未触及真实用户目录或安装：

```sh
git diff --stat HEAD
git diff --check HEAD
git diff HEAD -- internal | git hash-object --stdin
gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go
env GOCACHE=/private/tmp/agent-deck-go-build go vet -mod=vendor ./internal/store ./internal/telemetry
scripts/run-go-test.sh ./internal/store ./internal/telemetry
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run 'Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
scripts/run-go-test.sh ./internal/store -count=5 -run '^TestI3Deferred(SingleWriter|SourcePublicationBeforeReservation|UnpublishedBeforeReservation)$'
```

- `git diff --check HEAD`、`gofmt -l`（无输出）、`go vet -mod=vendor ./internal/store ./internal/telemetry` 均退出 0；候选差异严格限于三个测试文件（+1171/−32），指纹 `9e2ee0efbae700b5aec8f9f33b3ab61bb43cccc4`。
- `scripts/run-go-test.sh ./internal/store ./internal/telemetry` 退出 0（两包整包通过）。
- 任务 1 三包定向命令退出 0（全部通过）。
- 新增用例稳定性复跑 `scripts/run-go-test.sh ./internal/store -count=5 -run '^TestI3Deferred(SingleWriter|SourcePublicationBeforeReservation|UnpublishedBeforeReservation)$'` 退出 0（5 轮零抖动）。
- HEAD 旧头对照（`-overlay` 恢复 HEAD 版 `internal/telemetry/ownership_test.go`，运行 `^TestLateRolloutFileRetractsOnTheNextSettle$`）退出 0。

#### 变异与对照结果表

下表命令前缀均为 `scripts/run-go-test.sh -overlay <overlay>`（均编译通过，0 次 build failed）。`锁集` 指 `./internal/store -run '^Test(SettleTelemetry|I3Deferred)'`；`单写锁集` 指 `./internal/store -run '^Test(SettleTelemetryReservesWriterBeforeReading|I3DeferredSingleWriter|I3DeferredSnapshotAndReservedWriter)$'`（避开 `SetMaxOpenConns(1)` 取消用例的连接池阻塞，直测多连接绕行）；`双包核心` 指 `./internal/store ./internal/telemetry -run '^Test(SettleTelemetry|I3|BackgroundConversation|JSONLConversation|LateJSONL|LateRollout|RebuildLoss)'`。

总计执行 **29 项行为变异**（R4 闭环 3 项 + R1–R3 回归 4 项 + 读取前移 10 项 + 绕行变异 12 项）：击杀 **27 项**（均见 `--- FAIL:`），逃逸 **2 项**（`B6c`、`B6d`，均暴露同一结构性缺口 `TSC-T1-R5-F1`）。总计执行 **13 项等价改写对照**（7 项常规等价 + 6 项驱动/语法边界压力对照）：通过 **9 项**，误报失败 **4 项**（`E9`、`E10`、`E11`、`E12`，分别对应 `F3`、`F4`、`F2`、`F1`）。

| 类别与编号 | 变异或等价改写内容 | 命令其余参数 | 退出码及结果 |
| --- | --- | --- | --- |
| R4-F1 闭环 | 直接 `session_id` `EXISTS` 预查移至 `beginTelemetrySettlement` 前（`s.DB`） | 锁集 | 1，击杀：`TestI3DeferredSingleWriter`、`TestI3DeferredSourcePublicationBeforeReservation/direct` |
| R4-F2 闭环 | `beginReservedWrite` 内预留前读 `inventory_runs` 并遇 517 回滚重开重试 | 锁集 | 1，击杀：`TestI3DeferredSingleWriter`（`begins=2 rollbacks=1 busy517=1`） |
| R4-F3 闭环 | 未发布清单查询移至 `beginTelemetrySettlement` 前（`s.DB`） | 锁集 | 1，击杀：`TestI3DeferredSingleWriter`、`TestI3DeferredUnpublishedBeforeReservation` |
| R1-F1 回归 | 未发布清单阻挡阶段将保留事件 `input_tokens` 置 0 | `./internal/store -run '^TestI3OwnershipLegacyUnpublishedRollout$'` | 1，击杀：`TestI3OwnershipLegacyUnpublishedRollout` |
| R2-F2 回归 | 旧归属第三个 `EXISTS` 移除 `thread_id = ?` 关联 | `./internal/store -run '^TestI3OwnershipLegacyCheckpointRewrite$'` | 1，击杀：`TestI3OwnershipLegacyCheckpointRewrite` |
| R2-F3 回归 | 清单边界 `received_at < ?` 放宽为 `<=` | `./internal/store ./internal/telemetry -run '^Test(I3OwnershipInventoryBoundary\|I3OwnershipCheckpointOnly\|BackgroundConversation)'` | 1，击杀：`TestI3OwnershipInventoryBoundary`、`TestBackgroundConversationSettlesOnceAndSurvivesRepeatedPasses`、`TestI3OwnershipCheckpointOnly` |
| R3-F1 回归 | `readTelemetrySourceThreads` 整体移至 `beginTelemetrySettlement` 前（`s.DB`） | 锁集 | 1，击杀：`TestI3DeferredSingleWriter`、`TestI3DeferredSourcePublicationBeforeReservation/parent`、`TestI3DeferredUnpublishedBeforeReservation` |
| 读取前移 H1 | `PreserveSourceCoverage` 的 `sqlite_master` 检查前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H2 | `PreserveSourceCoverage` 的完整清单头查询前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H3 | `retractIncompleteTelemetry` 的不完整线程枚举前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H4 | `retractIncompleteTelemetry` 的已计入贡献 `EXISTS` 前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H5 | `max(i.captured_at)` 清单时间查询前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H6 | `telemetrySettleNeedsSources` 前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H7 | `readTelemetrySourceThreads` 的 `usage_source_files` 扫描前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H8 | `orphanCodexFactPathsSQL` 递归 CTE 前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H9 | 活跃线程 `SELECT DISTINCT thread_id` 前移至 `s.DB` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 读取前移 H10 | 结算循环内将 `ensureContributions` 查询改走 `s.DB` | 单写锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 绕行 B1 | 预留后另开 `s.DB.Conn(ctx)` 读取 `usage_source_files` | 单写锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 绕行 B2a | 预留前经 `s.DB.PrepareContext` 预编译读取 `usage_source_files` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` |
| 绕行 B2b | 事务内预留前经 `tx.PrepareContext` 预编译读取 `inventory_runs` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` 等 5 项 |
| 绕行 B3 | 事务内预留前经 `tx.ExecContext` 执行 `SELECT count(*) FROM inventory_runs` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` 等 5 项 |
| 绕行 B4 | 事务内预留前普通 `tx.QueryRowContext` 读 `inventory_runs` | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` 等 7 项 |
| 绕行 B5 | 拆为两次各自预留写锁的事务（先提交再开第二事务） | 锁集 | 1，击杀：`TestI3DeferredSingleWriter`（`begins=2 commits=2`） |
| 绕行 B6a | 事务内预留前多语句 `tx.ExecContext("SELECT 1; SELECT count(*) FROM inventory_runs")` | 锁集 | 1，击杀：5 项（其中 `SingleWriter` 因列数不匹配报错，揭示 `F1`） |
| 绕行 B6b | 事务内预留前多语句 `tx.ExecContext("SELECT 1; SELECT 1,2,3,4,5,6,7,8 FROM inventory_runs")` | 锁集 | 1，4 项外部写用例报 517 击杀，但 `TestI3DeferredSingleWriter` 未报越界（揭示 `F1`） |
| 绕行 B6c | 预留前多语句 `s.DB.ExecContext("SELECT 1; SELECT 1,2,3,4,5,6,7,8 FROM inventory_runs")` | 锁集 | 0，**逃逸**（见 `TSC-T1-R5-F1`） |
| 绕行 B6d | 预留前多语句 `s.DB.ExecContext("PRAGMA busy_timeout=5000; UPDATE telemetry_observations SET state=state WHERE 0")` | `./internal/store -run '^TestI3DeferredSingleWriter$'` | 0，**逃逸**并在 `a.inspect` 上二次执行写语句（见 `TSC-T1-R5-F1`） |
| 绕行 B6e | 预留前多语句 `s.DB.ExecContext("PRAGMA busy_timeout=5000; SELECT count(*) FROM inventory_runs WHERE 0")` | `./internal/store -run '^TestI3DeferredSingleWriter$'` | 1，因 `Scan` 列数不匹配失败（揭示 `F1`） |
| 绕行 B7 | `tx.Commit()` 之后经 `s.DB` 执行读查询 | 单写锁集 | 1，击杀：`TestI3DeferredSingleWriter`（`inTx=false`） |
| 绕行 B8 | 事务内预留前执行 `PRAGMA data_version`（真实钉住 WAL 快照） | 锁集 | 1，击杀：`TestI3DeferredSingleWriter` 等 7 项 |
| 等价 E1 | 事务内预留前增加无快照常量查询 `SELECT 1` | 锁集 | 0，通过（无误报） |
| 等价 E2 | 事务内预留前增加连接设置查询 `PRAGMA busy_timeout` | 锁集 | 0，通过（无误报） |
| 等价 E3 | `max` 改 `MAX` 且三分支 `EXISTS` 调整谓词与分支顺序 | 双包核心 | 0，通过（无误报） |
| 等价 E4 | 事务内将三分支 `EXISTS` 拆分为三次独立查询 | 双包核心 | 0，通过（无误报） |
| 等价 E5 | `SELECT DISTINCT thread_id` 改写为 `GROUP BY ... ORDER BY` | 双包核心 | 0，通过（无误报） |
| 等价 E6 | 初始化时新增非唯一索引 `usage_source_files(session_id)` | 双包核心 | 0，通过（无误报） |
| 等价 E7 | 写锁预留目标表改为 `UPDATE inventory_runs SET state=state WHERE 0` | 锁集 | 0，通过（无误报） |
| 等价 E8a | 事务内用 `tx.PrepareContext` 预编译证据 `EXISTS` 查询 | 锁集 | 0，通过（无误报） |
| 等价 E8b | `ensureContributions` 中 `INSERT INTO usage_events` 改用 `tx.PrepareContext` | 锁集 | 0，通过（无误报） |
| 等价 E8c | `ensureContributions` 两条 `INSERT` 均改用 `tx.PrepareContext` | 锁集 | 0，通过（无误报） |
| 等价 E9 | 证据 `EXISTS` 改用标准命名参数 `sql.Named("t", thread)` | 锁集 | 1，**误报**：`TestI3DeferredSingleWriter` 报 `missing named argument "t"`（见 `TSC-T1-R5-F3`） |
| 等价 E10 | 事务内预留后创建并使用连接局部 `TEMP TABLE` | 锁集 | 1，**误报**：`TestI3DeferredSingleWriter` 报 `no such table: _i3_tmp_threads`（见 `TSC-T1-R5-F4`） |
| 等价 E11 | `beginReservedWrite` 中预留语句改用 `tx.PrepareContext` | 锁集 | 1，**误报**：4 项锁用例因 `onBusy` 跳过失败（见 `TSC-T1-R5-F2`） |
| 等价 E12 | `deleteContribution` 两条 `DELETE` 合并为单次多语句 `tx.ExecContext` | `./internal/store -run '^TestI3DeferredSingleWriter$'` | 1，**误报**：`a.inspect` 真实执行第二条 `DELETE` 触发 10.44 s `SQLITE_BUSY (5)`（见 `TSC-T1-R5-F1`） |

所有临时 overlay、探针、隔离测试目录与日志均已在运行后清理，工作树未做任何修改。

## Round 6 — 2026-12-20

### 📋 lock-and-ownership-oracle 任务复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 总结

- 独立冷上下文只读复评。实际运行环境：T3 Code / OpenCode，模型 `openai/gpt-6.2-sol`（GPT-6.2 Sol），配置档位 `high`（由当前线程配置确认）。
- 候选：`t3/telemetry-settlement-contention`，HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`。前后 `git diff HEAD -- internal | git hash-object --stdin` 均为 `e960d5f633becebbdb2f2569ddc90e9067e4ea52`，与委托一致。受跟踪差异仅为 `internal/store/telemetry_ownership_test.go`、`internal/store/telemetry_settle_lock_test.go`、`internal/telemetry/ownership_test.go`；生产代码与 HEAD 一致。`git diff --check HEAD` 退出 0。
- 方法：按任务 1 和架构限定后续改动范围，核对候选与 Round 1–5 的记录；用隔离 WAL 数据库和临时 Go overlay 复现指定案例、抽查历史变异，并运行任务 1 定向与两包整包验证。工具链为 Go 1.27.4（darwin/amd64）。完成门禁保留委托指定状态，未查询或写入 CEv1。

#### 上轮发现处置

- **TSC-T1-R5-F1（P2）OPEN。** 多语句部分已修复。`internal/store/telemetry_settle_lock_test.go:104–110` 在发送 `EXPLAIN` 前拒绝内部或多余的分号。B6c 和 B6d 均在 `TestI3DeferredSingleWriter` 产生 `--- FAIL` 和明确的 `settlement audit does not support multi-statement SQL or embedded semicolons` 诊断。检查连接以 `query_only(1)` 打开（同文件 `:517`）；隔离探针查得 `query_only=1`，直接写主库返回 `SQLITE_READONLY (8)`。E12 按裁定可接受：同一用例在 1.12 秒以该诊断失败，整次 E12 日志无 `SQLITE_BUSY`、探针编译错误或超时。
  - **仍未满足无副作用要求。** `internal/store/telemetry_settle_lock_test.go:111–117` 在提交后退回独立检查连接。正常结算的释放回调（`internal/store/telemetry.go:367–375`）恢复实际连接的 `PRAGMA busy_timeout=5000` 时，审计在独立检查连接上发出 `EXPLAIN PRAGMA busy_timeout=5000`。vendored SQLite 在准备该 PRAGMA 时已经调用 `sqlite3_busy_timeout`（`vendor/modernc.org/sqlite/lib/sqlite_g_0000000000000003.go:75022–75036`）；`query_only` 阻止主库写入，但不会阻止这个连接设置。无产品变异的补充探针 `TestI3DeferredReviewInspectionSideEffect` 在同一次成功结算前后读回检查连接，得到 `before=0 after=5000`，产生 `--- FAIL` 且无编译错误。此路径是当前的超时恢复契约，无需引入新的 SQL 写法即可触发。它不表示业务表被重放写入。
  - **修法方向：** 保留分号拒绝在前；对写者入口已知的连接级 `PRAGMA busy_timeout` 读取和设置直接分类，不送入任何检查连接。不要豁免会访问持久数据的 PRAGMA。用上述探针确认审计前后检查连接的超时不变。
- **TSC-T1-R5-F2（P3）CLOSED。** `internal/store/telemetry_settle_lock_test.go:152–217` 无条件包装预编译语句，并与直接执行路径共用 `afterExec`、`afterQuery`。E11 把预留语句改为 `PrepareContext` 后，在同一事务内执行并重试，三包定向退出 0。补充夹具在 `audit=nil` 下仅通过已预编译语句触发真实写竞争、成功写入及读取，实测 `onBusy=1 afterRead=1 afterWrite=1`。
- **TSC-T1-R5-F3（P3）CLOSED。** `internal/store/telemetry_settle_lock_test.go:117` 原样转发 `[]driver.NamedValue`。E9 将三个直接证据分支的占位符均改为 `:t`，通过 `sql.Named("t", thread)` 绑定；三包定向退出 0。
- **TSC-T1-R5-F4（P3）CLOSED。** `internal/store/telemetry_settle_lock_test.go:111–117` 在已确认预留的连接上通过底层驱动检查 SQL，可见该连接的临时表。E10 在预留后创建 `_i3_tmp_threads`，并通过独立调用删除、查询其行数；三包定向退出 0。

#### 命令与结果

每次 Go 测试均通过仓库包装器运行，使用隔离的临时 HOME、XDG、状态目录和日志目录。

```sh
selection='Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run "$selection"
scripts/run-go-test.sh ./internal/store ./internal/telemetry
# 每个变异、等价对照及额外观察均用独立 overlay：
scripts/run-go-test.sh -overlay "$overlay" ./internal/store ./internal/telemetry ./internal/usage -run "$selection"
```

- 候选三包定向通过：`internal/store` 39.844 s、`internal/telemetry` 13.189 s、`internal/usage` 14.024 s。Go 包装器报告通过；其外层汇总脚本随后因占用 zsh 的只读变量 `status` 而退出，未影响已完成的 Go 结果。两包整包另行运行并退出 0：`internal/store` 347.844 s、`internal/telemetry` 49.708 s，共 308 个顶层用例、含子用例 528 项通过。
- 指定复现：B6c（预留前多语句读）与 B6d（预留前多语句写）各退出 1，均由 `TestI3DeferredSingleWriter` 的多语句诊断击杀。B6d 在其他存在持锁者的测试还从受测语句本身收到 `SQLITE_BUSY`，不计入审计击杀依据。E9、E10、E11 各退出 0。E12（合并两条 `DELETE`）退出 1，唯一失败为预期的 `TestI3DeferredSingleWriter` 多语句诊断。检查连接副作用探针退出 1。
- 历史回归抽查如下，均退出 1、有所列 `--- FAIL`，所有 overlay 日志均无编译失败。

| 已关闭项 | 复现 | 结果 |
| --- | --- | --- |
| `TSC-T1-R1-F1` | 未发布清单阻挡时把保留事件的 input 清零 | `TestI3OwnershipLegacyUnpublishedRollout`：`otel:1` 实际八列 `[0 3 7 0 0 2 0 0]`，期望 `[13 3 7 0 0 2 0 0]`。 |
| `TSC-T1-R2-F3` | 清单捕获时间比较从 `<` 改为 `<=` | `TestI3OwnershipInventoryBoundary`、`TestI3OwnershipCheckpointOnly` 等检出同刻提前入账。 |
| `TSC-T1-R3-F1` | 将 `readTelemetrySourceThreads` 整体移到预留前的 `s.DB` | `TestI3DeferredSingleWriter` 检出事务外访问；`TestI3DeferredSourcePublicationBeforeReservation/parent` 检出重复计量 `rows=2 net=[26 6 14 0 0 4 0 0]`。 |
| `TSC-T1-R4-F2` | 预留前读 `inventory_runs`，遇 517 回滚重开重试 | `TestI3DeferredSingleWriter` 检出预留前读及 `begins=2 commits=1 rollbacks=1 busy517=1`。 |

本轮不含组合验收或性能验证。工作树未修改；临时 overlay、测试状态和日志已清理。

#### 新发现

无。检查连接的 `busy_timeout` 变化是上轮 F1 的无副作用要求仍未满足，沿用原编号。

## Round 7 — 2026-12-20

### 📋 `lock-and-ownership-oracle` 第 7 轮独立复评

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。本轮没有新增 `TSC-T1-R7-F<n>` 发现。

#### 🟢 上轮发现处置

- **`TSC-T1-R5-F1`（P2）CLOSED。** `internal/store/telemetry_settle_lock_test.go:100–145` 先拒绝多语句，再仅匹配 `PRAGMA busy_timeout` 的读取和非负整数字面量赋值，直接跳过 `EXPLAIN`。生产入口读取、临时清零、获锁恢复与释放恢复均符合该分类（`internal/store/telemetry.go:356–416`）。普通成功结算和另一个启用完整覆盖头的 WAL 夹具，独立检查连接均实测 `before=0 after=0`；后一夹具确认执行了覆盖恢复 `UPDATE`，结算后覆盖仍是 `complete`。只移除分类分支、保留新增断言时，`TestI3DeferredSingleWriter` 在一次成功结算后产生 `--- FAIL`，报告 `before=0 after=5000`。事务内预留前读取 `PRAGMA data_version` 仍报 `database access outside reserved writer`（`inTx=true write=false`）；没有泛化豁免 PRAGMA。B6c、B6d 都在编译前以多语句诊断被同一测试击杀。
- **`TSC-T1-R5-F2`（P3）CLOSED。** E11 把预留语句改为预编译执行，三包定向通过，覆盖直接执行与预编译共用的写竞争回调，无回退。
- **`TSC-T1-R5-F3`（P3）CLOSED。** E9 配合 `sql.Named("t", thread)` 使用命名参数，三包定向通过。
- **`TSC-T1-R5-F4`（P3）CLOSED。** E10 在预留后创建、清空并查询连接本地临时表，三包定向通过。

#### 📝 总结

- 审阅对象：`telemetry-settlement-contention` 任务 1；分支 `t3/telemetry-settlement-contention`，HEAD `710d002b5a6b7b7fcee561a94a613ba240660e25`。前后 `git diff HEAD -- internal | git hash-object --stdin` 均为 `bce3a1e555b75d2a243b4719a68821a7979dfbe1`，与委托一致。受跟踪变化仅在 `internal/store/telemetry_ownership_test.go`、`internal/store/telemetry_settle_lock_test.go`、`internal/telemetry/ownership_test.go`，生产源码与 HEAD 一致。已有未跟踪的评审历史保留。
- 评审者与方法：T3 Code / OpenCode，`openai/gpt-6.2-sol`（GPT-6.2 Sol），档位 `high`，由当前线程配置确认。独立冷上下文、只读核对任务和架构范围，以及前六轮发现；对照现行源码与 vendored SQLite，使用 Go 1.27.4（darwin/amd64）、隔离 HOME／XDG／状态根、WAL 夹具及临时 Go overlay。
- SQL 路径核对：`internal/store/telemetry.go:344–661`、`internal/store/telemetry_ownership.go:120–289` 和 `internal/store/source_coverage.go:19–39` 涉及的连接设置只有 `busy_timeout`。其他语句为普通查询（含递归 CTE）或 DML；覆盖恢复是事务内的条件 `UPDATE`，相关触发器也是 DML。已确认预留后的这些语句在受测连接上编译；完成覆盖头的探针中，独立检查连接只收到 `EXPLAIN UPDATE telemetry_observations SET state=state WHERE 0`。没有发现其他现行语句会在 `EXPLAIN` 准备阶段修改独立检查连接的设置。SQLite 的特殊行为有源码佐证：`vendor/modernc.org/sqlite/lib/sqlite_g_0000000000000003.go:75022–75036` 在准备 `PRAGMA busy_timeout=N` 时已调用 `sqlite3_busy_timeout`。
- 范围限于现行候选及任务 2 之后计划中的改动。按委托范围，未计划的多语句由明确诊断拒绝可接受。本轮为任务 1 的判据复评，未验证后续任务的装配或性能，完成门禁未查询或写入。

#### 命令与结果

```sh
selection='Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run "$selection"
scripts/run-go-test.sh ./internal/store ./internal/telemetry
gofmt -l internal/store/telemetry_ownership_test.go internal/store/telemetry_settle_lock_test.go internal/telemetry/ownership_test.go
go vet -mod=vendor ./internal/store ./internal/telemetry
git diff --check HEAD
```

`gofmt -l` 没有输出，`go vet` 与 `git diff --check HEAD` 退出 0。

候选三包定向退出 0：`store` 19 / 42，`telemetry` 7 / 7，`usage` 2 / 2，合计 28 个顶层用例、含子用例 51 项通过，0 跳过。各包数字表示“顶层通过数 / 含子用例通过数”。

候选两包整包退出 0：`store` 254 / 458，`telemetry` 54 / 70，合计 308 个顶层用例、含子用例 528 项通过；`store` 另有 3 项跳过，未计入通过数。

以下各项均独立通过 `scripts/run-go-test.sh -overlay "$overlay"` 执行。表内选择器默认为 `./internal/store -run`；“三包定向”使用上面的三包及 `$selection`。七项负对照均退出 1、出现 `--- FAIL`、无编译失败。

| 对照或回归 | 选择器或范围 | 退出码与观察 |
| --- | --- | --- |
| 普通结算探针；完整覆盖头探针 | `^TestI3DeferredSingleWriter$` | 分别退出 0，均 `0 → 0`；第二项观测到覆盖恢复 SQL，核实覆盖头仍完整 |
| 去掉 `busy_timeout` 分类 | `^TestI3DeferredSingleWriter$` | 1，新增断言报 `before=0 after=5000` |
| 预留前 `PRAGMA data_version` | `^TestI3DeferredSingleWriter$` | 1，审计发现 `inTx=true write=false` 的预留前访问 |
| B6c：预留前双 `SELECT` | `^TestI3DeferredSingleWriter$` | 1，审计拒绝多语句 |
| B6d：预留前 `PRAGMA busy_timeout=5000; UPDATE …` | `^TestI3DeferredSingleWriter$` | 1，审计拒绝多语句 |
| E9、E10、E11 | 三包定向 | 分别退出 0；命名参数、连接局部 TEMP 表、预编译预留均无误报 |
| `TSC-T1-R1-F1`：未发布阶段清零已计入事件的 input | `^TestI3OwnershipLegacyUnpublishedRollout$` | 1，账本 `[0 3 7 0 0 2 0 0]`，期望 `[13 3 7 0 0 2 0 0]` |
| `TSC-T1-R2-F3`：库存比较 `<` 放宽为 `<=` | `^TestI3OwnershipInventoryBoundary$` | 1，检出同刻提前入账 |
| `TSC-T1-R3-F1`：来源证据读提前至预留前的 `s.DB` | `^TestI3Deferred(SingleWriter\|SourcePublicationBeforeReservation)$` | 1，审计检出事务外读；`parent` 子用例另检出重复计量，`rows=2 net=[26 6 14 0 0 4 0 0]` |

三项历史抽查均保持 CLOSED。未修改工作树；临时 overlay、测试状态和测试日志已清理。

验证记录说明：首次候选基线两条 Go 命令均退出 0，但外层统计未匹配 Go 的 `ok` 行格式；修正统计后重跑相同命令取得计数。覆盖头探针初次在写入来源夹具前设为 `complete`，夹具触发器在结算前已将其置为 `update_pending`；把覆盖头绑定移到来源夹具写入后，并明确断言结算前的头为 `complete`，以修正后的探针作为证据。
