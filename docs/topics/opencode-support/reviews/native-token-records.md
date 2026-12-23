---
status: active
topic: opencode-support
subject: native-token-records
---

# native-token-records 任务评审

## Round 1 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 8/10。** 解码实现符合已核实的上游结构与主要计量契约，未发现已证实的产品计量错误；有两项可复现的测试保护缺口，均有上游真实生产路径依据。
- **评审者：** 独立冷评审者，第 1 轮；Codex `gpt-6.3-astra`，推理档 `medium`。作者为 OpenCode `openai/gpt-6.2-sol`（high）。
- **候选：** `t3/opencode-usage-design`，HEAD `093841f4e9160dd7c9efa9cc8a2b5925f7d9b02a`；`internal/ingest/opencode_records.go` 与同名测试，均为新增。
- **开始指纹：** `8089d103d449e8c869d731246960bb641892e2e8`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 契约逐条核对；对照上游 OpenCode v2.4.6 与 v2.6.3 源码；隔离的合成 SQLite；定向测试与整包回归；变异及对照实验。全部在临时副本与隔离 HOME、状态目录中执行，仓库未修改。
- **未覆盖：** 全仓、race、真实数据库、真实客户端，以及后续任务的端到端验收。

### 发现清单

#### OC-T2-R1-F1 · P2 · 未完成助手消息的真实缺字段形态未受保护

- 位置：`internal/ingest/opencode_records_test.go:208-254`，对应实现 `internal/ingest/opencode_records.go:221-233`。
- 现有晚完成用例的初始数据显式写入 `time.completed:null`，同时已带完整 token 与 `finish:"stop"`。上游两个版本在新建助手消息时只设置 `time.created`，重试时也会清除 `time.completed`，真实的未完成投影是字段缺失而不是 null。
- 复现输入：消息数据只有 `model`（`providerID` 与 `id`）和 `time.created`；随后同一消息写入 `time.completed` 与完整五列。
- 变异证据：删除实现中对「缺失」的分支、只保留「null」分支后，原有定向测试仍 27/27 通过；换成上述缺字段投影后出现 `--- FAIL: TestOpenCodeRecordsLateCompletionAndInPlaceRevision`，变异结果错误地返回 `no_token_evidence` 并产生 Unix 纪元日期。原实现对新增场景通过。
- 建议：保留显式 null 用例，增加缺失完成时间、finish 与 tokens 的初始助手投影，断言 `pending_completion`、零事件时间、拒绝综合折算，以及同键完成后的正确归属。

#### OC-T2-R1-F2 · P3 · 非 `finish=error` 的终态失败标记缺少独立保护

- 位置：`internal/ingest/opencode_records_test.go:256-274`，对应实现 `internal/ingest/opencode_records.go:220`。
- 现有失败用例同时设置 `finish:"error"` 与 `error.type`，删除后者的识别逻辑也不会让测试失败。上游两个版本的失败步骤允许 `finish:"content-filter"`，v2.6.3 的事件发布路径保留该 finish，并由消息投影写入 error、完成时间和可用计量。
- 复现输入：`finish:"content-filter"`、非空 `error.type`、完成时间 220、五列 `40/10/2/24/3`。
- 变异证据：删除按 `error_type` 识别失败的条件后，原有定向测试仍 27/27 通过；把失败夹具的 finish 改为 `content-filter` 后出现 `--- FAIL: TestOpenCodeRecordsFailedWithUsage`，变异结果保留了用量但失败标记为假。原实现对新增场景通过。
- 建议：增加 `content-filter` 失败用例，独立断言失败标记、原始五列、终态时间和综合折算，保留普通失败与无用量失败用例。

### 逐项核验

| 项目 | 判断 |
| --- | --- |
| 文件所有权 | 通过。开始与结束都只有指定的两个新增文件。 |
| 原始五列 | 通过。输入、输出、推理、缓存读、缓存写分开保留。 |
| 缺失、null、错误、真零 | 通过。四种状态独立，拒绝负数、错误类型与溢出；有效的部分列保留可核实的列，五列不完整时拒绝综合折算。 |
| 不完整与晚完成 | 实现通过，测试有缺口，见 `OC-T2-R1-F1`。 |
| 原位修订 | 通过。同一记录键保留，修订摘要变化，计量与完成时间更新。 |
| 带用量的失败 | 实现通过，测试有缺口，见 `OC-T2-R1-F2`。 |
| 压缩 | 通过。进行中的不计；完成的压缩只保留无日期明细；失败的压缩保留可核实的五列，不猜模型和日期。 |
| fork | 通过。`through` 排除边界及以前的继承行；`before` 按复制上界与真实消息 ID 形态区分间隙内的新行和副本；找不到可信父边界时隔离，不自行推断。 |
| 跨 Provider 同名 | 通过。使用原生 Provider 与模型的组合。 |
| 午夜与 DST | 通过。保留 UTC 毫秒，本地午夜、春季跳时与秋季重复小时均有覆盖。 |
| 四片折算 | 通过。`40/10/2/24/3` 折为 `40/12/24/3`，合计 79；推理按现有 CLI 契约归入输出，只计一次。 |
| 会话累计与明细 | 通过。独立字段，综合折算只接受消息明细，不把累计相加。 |
| 隐私白名单 | 通过。候选没有新增 SQL，没有正文、凭据、工具数据或原始 JSON 的输出路径；直接消费任务 1 的白名单投影，没有自行开库。 |
| 捕获代与格式 | 通过。校验格式版本、来源、逻辑键、捕获代与验证令牌，父记录用相同约束；入口与遍历检查取消，父读取错误向上传播。 |
| 来源删除 | 通过。没有撤回、删除或持久化动作。 |

上游结构核验：会话与消息表的表名、五列、fork 字段、消息序号与 JSON 数据在 v2.4.6 与 v2.6.3 中一致；五列口径为输入排除缓存、输出为可见输出、推理另列；助手完成时间可信，压缩的创建时间可能沿用进行中状态的时间；fork 的 `before` 用小于、`through` 用小于等于，复制保留序号并重写 ID；消息 ID 的形态符合候选的正则。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行，计数含子测试。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCodeRecords'` | 27 | 0 | 0 |
| `./internal/ingest` 整包（`-timeout 60m`） | 500 | 0 | 0 |
| 评审者新增的两个反例，原实现 | 2 | 0 | 0 |

### 变异

六项均为断言失败，无编译失败；另有上文两项发现对应的存活变异。

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 输出不再折入推理 | `--- FAIL: TestOpenCodeRecordsFiveColumnsAndPrivacy` |
| `through` 从小于等于改为小于 | `--- FAIL: TestOpenCodeRecordsForkDoesNotRecount` |
| 用消息创建时间替代完成时间 | `--- FAIL: TestOpenCodeRecordsLateCompletionAndInPlaceRevision` |
| 缺失值转换为已知零 | `--- FAIL: TestOpenCodeRecordsUnknownValues` |
| 丢弃失败助手消息 | `--- FAIL: TestOpenCodeRecordsFailedWithUsage` |
| 把任务 1 的投影从错误类型改为错误消息（白名单） | `--- FAIL: TestOpenCodeRecordsFiveColumnsAndPrivacy` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 9/10。Round 1 的两项发现均已关闭；实现整体重核未发现计量错误，也没有中断留下的残留。新增一项 P3 测试缺口。
- 评审者：独立冷评审者，第 2 轮；Claude `claude-opus-5-6`，medium。作者为 OpenCode 与 Codex，评审换了 harness。
- 候选：`t3/opencode-usage-design`，HEAD `093841f4e9160dd7c9efa9cc8a2b5925f7d9b02a`；候选指纹 `a763fea5a672b8b89791da9cd34a6c60290703eb`，开始与结束一致。实现 blob `9e3acc4f67fa4ffbb9ccbbf99e0a36fd6d3f5af2`，测试 blob `a09e5ef6574bfc70c31699bc9d999e1e74a002b6`。
- 方法：把实现文件当作未评审内容通读；对照上游 v2.4.6（`9f376361`）与 v2.6.3（`af61279c`）的消息投影、步骤发布、fork 投影、ID 生成和消息种类；用合成 SQLite 补充反例并做 34 项变异。全部在临时副本与隔离 HOME、状态目录中执行。
- 未覆盖：全仓测试、真实数据库、真实客户端、任务 3 及以后的端到端验收。
- 修复过程说明：Round 1 的修复先由作者线程开始，因额度用完中断，再由 Codex 新会话接手完成。旧候选没有快照，所以本轮把实现整体重核，结论不依赖「实现行为未变」。

### Round 1 发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `OC-T2-R1-F1`（P2） | 关闭 | `TestOpenCodeRecordsLateCompletionFromMissingFields` 的初始数据只有 `model` 与 `time.created`，与上游两个版本新建助手消息的形态一致。断言覆盖待完成状态、零事件时间、五列均为缺失、拒绝折算，以及完成后的时间、模型、五列和折算。复现原变异后出现 FAIL 行。 |
| `OC-T2-R1-F2`（P3） | 关闭 | `TestOpenCodeRecordsContentFilterFailureWithUsage` 使用 `finish:"content-filter"` 加 `error.type`、完成时间和五列。失败标记有独立断言。复现原变异后出现 FAIL 行。 |

观察，不计发现：上游内容过滤的真实错误类型是 `provider.content-filter`，用例写的是 `api`。实现只判断是否非空，不影响保护效果；用真实值另测，原实现通过。

### 实现逐项核验

| 项目 | 判断 |
| --- | --- |
| 原始五列 | 通过。五列分开保留。 |
| 缺失、null、错误、真零 | 通过。四态独立；五列不全、负数或溢出时拒绝折算，可核实的列仍保留。 |
| 不完整与晚完成 | 通过。缺失与 null 都判为待完成；重启后仍带旧 tokens 但无完成时间的形态也不计入。 |
| 原位修订 | 通过。键不变，计量与完成时间随当前行更新。 |
| 带用量的失败 | 通过。保留用量、终态时间和失败标记。 |
| 压缩 | 通过。进行中的不计；完成的只作无日期明细；失败的保留五列，不猜模型和日期。 |
| fork | 通过。`through`、`before`、边界前无消息、fork 的 fork 均计数正确；父会话或边界行缺失时隔离。 |
| 消息种类 | 通过。忽略的九种与上游两版一致，其他未知种类标为不支持。 |
| 跨 Provider 同名 | 通过。使用原生 Provider 与模型的组合。 |
| 午夜与 DST | 通过。保存 UTC 毫秒时刻。 |
| 四片折算 | 通过。`40/10/2/24/3` 折为 `40/12/24/3`，推理只计一次。 |
| 会话累计与明细 | 通过。字段独立，没有相加路径。 |
| 隐私白名单 | 通过。没有新增 SQL，也没有正文、凭据、工具数据或原始 JSON 的输出路径。 |
| 捕获代与格式版本 | 通过。父子记录都校验捕获代、谱系、键与令牌。 |
| 取消与错误传播 | 实现通过；父读取错误缺测试，见 `OC-T2-R2-F1`。 |
| 来源删除 | 通过。没有撤回、删除或持久化动作。 |
| 范围 | 通过。非文档改动只有两个新文件，没有碰公共键、CLI、持久化、迁移或其他客户端。 |

### 新发现

#### OC-T2-R2-F1 · P3 · 父会话读取失败的错误传播没有测试保护

- 位置：`internal/ingest/opencode_records.go:286-288`；测试宜补在 `TestOpenCodeRecordsCaptureBinding` 附近。
- 问题：把 `return fork, err` 改成 `return fork, nil` 后，现有 29 项测试全过。现有用例只覆盖父记录捕获代不符和入口处已取消，没有覆盖父读取本身返回错误。
- 真实触发：任务 1 的读视图有 15 秒时限。读完子会话后视图到期或被取消，再读父会话就会返回错误。
- 复现输入：会话 `s` 含消息 `bound`；会话 `fork` 以 `through` / `bound` 从 `s` 分出，并有一条序号 2 的新助手消息；读出 `fork` 后关闭快照，再用未取消的 context 解码。
- 结果：原实现返回 `context canceled`。变异版返回 nil 错误，并把这条正常的新消息标为 `unresolved_fork`。
- 影响：当前实现正确。若将来退化，读取失败会被当成「父会话不存在」。任务 1 的提交前复验应会拒绝已失效的视图，所以定为 P3。
- 建议：增加上述用例，断言返回错误且结果为空。实现无需改动。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行，计数含子测试。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCodeRecords'` | 29 | 0 | 0 |
| `-race ./internal/ingest -run '^TestOpenCodeRecords'` | 29 | 0 | 0 |
| `-timeout 60m ./internal/ingest` 整包 | 502 | 0 | 0 |
| 评审者补充的 3 个反例，原实现 | 3 | 0 | 0 |

### 变异

共 34 项，击杀 29 项，存活 5 项，均无编译失败。击杀项各有 FAIL 行，涉及的用例为 `TestOpenCodeRecordsFiveColumnsAndPrivacy`、`ForkDoesNotRecount`（`through`、`before`、`unresolved`）、`LateCompletionAndInPlaceRevision`、`LateCompletionFromMissingFields`、`ContentFilterFailureWithUsage`、`UnknownValues`（含 `missing-provider`、`overflow`、`missing-fields`）、`FailedWithUsage`、`CompactionUndated`、`ProviderAndProjectIdentity`、`CaptureBinding`、`EventTimeMidnightAndDST`。

| 存活变异 | 判断 |
| --- | --- |
| 吞掉父读取错误 | 测试缺口，即 `OC-T2-R2-F1`。补充反例后出现 FAIL 行。 |
| 停用 `before` 的复制上界 | 不算缺口。上游副本 ID 都带 `_序号` 后缀，由后缀规则得到相同结果。 |
| 去掉 `before` 边界后的直接放行 | 不算缺口。OpenCode 自行生成的 ID 结果相同；只有调用方自定义压缩 ID 才可能不同，未见内置调用这样做。 |
| 去掉失败压缩的归属保护 | 不算缺口。上游失败压缩不写模型，结果相同。 |
| 不比对验证令牌 | 不算缺口。真实读取总是返回相同令牌，不符只能靠伪造。 |

留给任务 3：父会话被删或边界行被回退后，fork 的新用量会转为隔离状态；已入账的用量不得因此减少，由任务 3 的留存逻辑保证。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 10/10。Round 2 唯一遗留发现已关闭，无新发现。
- 评审者：独立冷复评者，第 3 轮；Codex `gpt-6.3-astra`，medium，新冷会话。修复者为 Codex `gpt-6.2-sol`；独立性依据是新冷会话并更换模型，Round 2 由另一家 harness 评审。
- 候选：`t3/opencode-usage-design`，HEAD `093841f4e9160dd7c9efa9cc8a2b5925f7d9b02a`；候选指纹 `d74751725dd64378e5624d9cd69c8f0fe58bc3fa`，开始与结束一致。实现 blob `9e3acc4f67fa4ffbb9ccbbf99e0a36fd6d3f5af2`，测试 blob `f94409ea5864d1f957b806a71ad5a32d21030388`。
- 方法：核对任务 2 与架构、前两轮发现及候选差异；追踪快照关闭到父会话读取的错误传播路径；执行定向测试、三轮 race、整包回归与吞错变异。全部在临时副本、隔离 HOME、状态目录与合成 SQLite 中执行。
- 未覆盖：全仓测试、真实数据库、真实客户端、后续任务端到端验收。本轮未重复 Round 2 的全部变异与上游版本核验。

### 候选变更核验

- 实现 blob 与 Round 2 一致，本轮没有实现改动。
- 把当前测试文件第 545–576 行移除后计算得到 `a09e5ef6574bfc70c31699bc9d999e1e74a002b6`，等于 Round 2 记录的测试 blob。本轮只新增 `TestOpenCodeRecordsPropagatesParentReadError` 及其前置空行，共 32 行。

### 遗留发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `OC-T2-R2-F1`（P3） | 关闭 | 新用例先成功读取子会话，再显式关闭快照，然后用未取消的 context 解码；父会话查找进入真实的快照读取。断言用 `errors.Is` 检查取消错误，并检查整个返回值为空，同时保护错误传播与不得返回部分记录。不依赖墙钟或调度顺序，三轮 race 通过。吞掉父读取错误后该用例失败。 |

`OC-T2-R1-F1`、`OC-T2-R1-F2` 保持 Round 2 的关闭判断，修复内容完整保留。

### 新发现

无。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行，计数含子测试；race 按三轮累计。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCodeRecords' -count=1` | 30 | 0 | 0 |
| `-race ./internal/ingest -run '^TestOpenCodeRecords' -count=3` | 90 | 0 | 0 |
| `-timeout 60m ./internal/ingest -count=1` 整包 | 503 | 0 | 0 |

### 变异

1 项，击杀 1 项，正常编译。

| 变异 | FAIL 行 |
| --- | --- |
| 父读取错误改为返回 nil | `--- FAIL: TestOpenCodeRecordsPropagatesParentReadError` |

变异版返回 nil 错误，结果里出现了子会话的新消息。

Verdict: PASS
Completion gate: VERIFIED
