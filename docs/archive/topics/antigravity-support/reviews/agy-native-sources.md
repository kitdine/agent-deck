---
status: historical
topic: antigravity-support
subject: agy-native-sources
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-native-sources

## Round 1 — 2026-12-01

### 📋 代码评审报告：antigravity-support / agy-native-sources（Slice 2）

📊 综合评分: 78/100

✅ 结论: FAIL

#### 🟠 重要问题（阻塞，必须修复）

- **T2-R1-F1** `[P1]` [antigravity.go:179](../../../../../internal/ingest/antigravity.go#L179) — **高优先级日志暂不可读时静默回退低优先级副本并覆盖已索引文本**
  - **行为风险**：同一 `conversation_id` 同时存在 CLI 与 App 摘要时，发现阶段记录了 CLI 日志读取/准入失败，却继续接纳较低优先级的 App 日志且不再向上传递错误。实测复现：首扫索引 CLI 文本 `FirstOwner` 后，将 CLI 主日志替换为符号链接再扫，扫描返回 `nil`，`FirstOwner` 降为 0 条而被 App 副本 `LowerCopy` 静默替换。
  - 💡 **定向修复**：严格区分“已确认不存在”与“准入失败/暂不可读”。当高优先级拥有者暂不可读时，禁止低优先级副本静默接管，须保留既有已索引快照并将该会话标记为不完整（incomplete/partial）；同时用第三次扫描回归验证高优先级常规文件恢复后的自动恢复。
  - **处置**：`-> open`

#### 🟡 建议改进（阻塞，必须修复）

- **T2-R1-F2** `[P2]` [antigravity.go:77](../../../../../internal/session/antigravity.go#L77) — **RFC3339Nano 字符串字典序比较导致同秒内会话最近活跃时间回退**
  - **行为风险**：`laterAntigravityTime` 按字典序比较归一化后的 RFC3339Nano 字符串；整秒时间戳省略小数部分，ASCII `'Z'` 排在 `'.'` 之后，导致 `2026-11-20T12:00:00Z` 被误判晚于 `2026-11-20T12:00:00.1Z`（回退 100 ms），影响摘要时间择优与日志归约。
  - 💡 **定向修复**：改为解析 `time.Time` 瞬时值比较（保留空值为 unknown），同时审计切片 2 全范围（`ingest`/`usage`/`session`/`activity`）消除同类字典序时间戳比较，并补充正反参数顺序回归测试。
  - **处置**：`-> open`

#### 🟢 优点

- 摘要读取显式枚举允许列，且通过私有快照副本只读访问 SQLite。
- 首扫场景确认按 CLI > App 优先级选择主日志。

#### 📝 总结

- **Reviewed state**: `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`, Slice 2 (`agy-native-sources`) working tree 29 files, content SHA-256 `a2713b5a39564f68a713c13263a1feed2d9229f18341049d8c4035868841094a`。
- **Reviewer / Method / Scope**: 冷上下文独立代码评审（`codex` / `gpt-6.2-astra @ medium + priority`，由 Decisions API `gpt-6-luna` 选型）；主控核验后落盘。Target Class: `Production Code & Tests`。
- **Evidence**: 独立运行两条临时 Go overlay 合成回归探针复现 `T2-R1-F1` 与 `T2-R1-F2` 并清理临时文件，验证前后候选指纹一致；按早停规则于定位阻塞项后终止广度验证，Round 2 将执行完整 29 文件全量复评。
- **裁决说明**：存在 1 项 P1 与 1 项 P2 阻塞发现，裁决为 `FAIL`，定向修复后进入 Round 2 完整独立复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R1-F2** `[P2]` [session.go:1914](../../../../../internal/session/session.go#L1914) — 会话搜索仍按 RFC3339Nano 字符串排列 FTS 命中。同一会话的两条回复分别位于 `08:00:00Z` 和 `08:00:00.100000001Z` 时，原生 `session.Scan` 入库后，`session.Search` 错误地先返回整秒命中。会话归约、用量边界和工具完成时间的定向回归通过。
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。按时间瞬间降序排序，保留未知时间置后和等时稳定次序。用 `session.Search` 入口覆盖同秒分数、纳秒精度及等值。
- **T2-R2-F1** `[P2]` [usage.go:2203](../../../../../internal/usage/usage.go#L2203) — 同一 Antigravity 步骤和工具 ID 在首次扫描记录为 `started`，随后补入 `completed` 和有效 `completed_at`，再次扫描后仍只有原进行中行。已存在的 Antigravity 活动键触发提前返回，阻止更新完成状态。
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。允许已验证的同一工具调用补全终态及合法完成时间，保留稳定事件键的单行去重和终态，新增重放回归。

#### 🟢 优点

- **T2-R1-F1 已闭合。** 原生 serving 回归覆盖拒读、恢复和损坏日志。拒读或损坏时两个库的覆盖均为 `partial`，用量和 FTS 保留上次成功数据。恢复后两个库均为 `complete`。确认主日志缺失时可选择形状合格的备用日志。[扫描回归](../../../../../internal/scanruntime/antigravity_test.go#L15) · [备用日志回归](../../../../../internal/ingest/antigravity_test.go#L62)

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，`cmd` 和 `internal` 下 29 个文件的 SHA-256 为 `5c890a6ff76fa279216a85fb449cd8de95a2e0ccf288e25bb995cfa8c695958f`。主控独立复核了指纹和两个入口的相关 SQL 与提前返回路径。
- 评审使用冷上下文独立 Codex `gpt-6.2-astra`，`reasoningEffort=high`，`serviceTier=priority`。任务指定的 Antigravity 定向命令命中 19 个顶层测试，8 个包通过。独立复现以隔离 home 和合成原生日志分别复现两项失败。按早停规则在复现后停止扩大验证。
- 裁决为 `FAIL`。`T2-R1-F1` 已关闭，`T2-R1-F2` 和 `T2-R2-F1` 待修复。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 3 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R3-F1** `[P2]` [antigravity.go:35](../../../../../internal/session/antigravity.go#L35) — 重放同一步骤时，增量扫描会重复索引可见文本。隔离测试先发布步骤 4 的 `PLANNER_RESPONSE`，再追加同一工具调用的终态记录。首次搜索命中 1 条，增量搜索命中 2 条，同一完整日志在空索引上搜索命中 1 条。工具表仍只记录 1 行。
  - 增量读取从已提交游标开始，步骤集合只覆盖本次读取。完整重建则会看到并合并两条记录，导致两条入口的搜索结果不同。
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。复用来源游标持久化已见步骤水位，发现可能跨游标重复时重建该来源。覆盖旧游标及低序号新步骤，断言同一日志的增量和全新搜索命中完整一致。

#### 🟢 优点

- **T2-R1-F1 已闭合。** 首选日志拒读或损坏时，用量和 FTS 均保留上次结果并报告 `partial`。常规文件恢复后覆盖回到 `complete`，确认主日志缺失时可选合法备用日志。[Serving 回归](../../../../../internal/scanruntime/antigravity_test.go#L15) · [备用来源回归](../../../../../internal/ingest/antigravity_test.go#L62)
- **T2-R1-F2 已闭合。** 原生 `Scan → Search` 依次返回较晚纳秒、两个等时记录、整秒和未知时间。等时记录的源时区表示不同，次序仍稳定。[搜索回归](../../../../../internal/session/antigravity_test.go#L148)
- **T2-R2-F1 已闭合。** 工具行可补全终态和合法的完成时间。独立夹具确认重放后仍为单行，保留首次来源、偏移、开始时间、模型与文件摘要，拒绝不同工具名的同 ID 终态。[重放条件](../../../../../internal/usage/ingestion_statements.go#L29) · [工具回归](../../../../../internal/usage/antigravity_test.go#L43)

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，`cmd` 和 `internal` 下 30 个文件的 SHA-256 为 `c7d0945d3d74262865ed39106bd260ae17a9f0e19dbafc5dd3ceff5a716078be`。复评开始、结束及主控复核均匹配。
- 冷启动独立评审使用 Codex `gpt-6.2-astra`，`reasoningEffort=xhigh`，`serviceTier=priority`。切片定向命令退出 0，8 个包共执行 21 个顶层测试。独立隔离测试用原生日志复现 `initial=1, incremental=2, fresh=1` 并退出 1。主控核对了游标恢复和发布分支。复现阻塞后停止扩大验证。
- 裁决为 `FAIL`，上一轮开放的两项已闭合，新增 `T2-R3-F1` 待修复。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 4 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 7.5/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R4-F1** `[P2]` [usage.go:1650](../../../../../internal/usage/usage.go#L1650) — 同一步骤冲突使首次有效记录的工具活动依赖扫描顺序。合成日志先记录步骤 4 的 12 个 input token 加 `run_command`，再记录同一步的 91 个 input token 加 `manage_task`。增量扫描保留 `12 / [run_command]`，空库全扫同一日志保留 `12 / []`。两种扫描均报告冲突。
  - `rejectedSteps` 按 `TurnIndex` 过滤整步的工具，包括获准发布的首次有效记录。架构要求保留已验证事实，重放结果应收敛。
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。将拒绝范围限制在发生冲突的记录及其工具，保留首笔有效活动。回归应比较增量及空库全扫的事件、工具集合和冲突覆盖。
- **T2-R4-F2** `[P2]` [antigravity.go:247](../../../../../internal/ingest/antigravity.go#L247) — 同一 inode 健康追加时，常规摘要更新使会话索引重建整个来源。在追加下一步的同时更新摘要 `step_count` 与 `last_modified_time`，可搜索到两条记录与新摘要时间，但 `session_metadata` 审计触发器记录了一次整源删除。
  - 摘要变化进入组合来源标识，当前会话游标复用要求该标识完全相等。现有追加回归监听 `session_sources` 的删除，而重建实际删除 `session_metadata` 和 `session_documents`。[游标判断](../../../../../internal/session/antigravity.go#L38) · [重建入口](../../../../../internal/session/session.go#L1090) · [旧回归](../../../../../internal/session/antigravity_test.go#L232)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。区分已验证物理日志的游标连续性与摘要发布代次，保留物理身份、前缀和发布时重验。覆盖正常追加伴随摘要变化，监听实际被重建的表。

#### 🟢 优点

- **T2-R1-F1 保持闭合。** 首选日志拒读或损坏时，两个库存均保留旧结果并标为 `partial`，恢复后回到 `complete`。确认缺失后可选合格备用日志。
- **T2-R1-F2 保持闭合。** 搜索覆盖纳秒、等时稳定顺序及未知时间。
- **T2-R2-F1 保持闭合。** 工具终态和合法完成时间可补入，后续旧状态或冲突终态保留已确认结果。
- **T2-R3-F1 已闭合。** 独立双来源探针验证增量和全新索引的搜索内容及顺序一致。此前未见的低序号步骤可索引，旧游标只重建目标来源一次。摘要稳定时连续健康追加不重建。损坏或未完成的日志保留之前命中。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，`cmd` 和 `internal` 下 30 文件 SHA-256 为 `91dd224335c88d9fd0a324ba325a0a7299ef7cc5e42bf21dcf177efe6f3233e2`。复评前后及主控独立复核均一致。
- 冷启动独立评审使用 Codex `gpt-6.2-astra`，`reasoningEffort=xhigh`，`serviceTier=priority`。切片定向测试命令退出 0，八包共命中 25 个顶层测试。独立合成测试分别经 `internal/usage` 和 `internal/session` 复现上述失败，均退出 1。主控按源和架构核实了整步过滤、组合身份与实际删除表。
- 裁决为 `FAIL`。前三轮的四项历史发现均闭合。本轮两项待修复，复现后早停，其余组合、全套、race 与真实客户端验收尚未覆盖。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

Slice 2 已完成三次自动修复及复评，下一次修复轮次待单独授权。

## Round 5 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 7.5/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R5-F1** `[P2]` [antigravity.go:81](../../../../../internal/usage/antigravity.go#L81) — 被拒绝的同一步记录仍覆盖 `usage_work_signals`。独立合成日志先发出 12 个 input token 和 `run_command`，同一记录的消息归类为 `fault`。次日重放 91 个 input token 和 `manage_task`。增量与全新扫描均报告 `partial`，保留偏移 59 的首次用量和工具，但信号时间被改为次日，分类被改为 `none`。
  - 同一物理偏移的拒绝判定只传给工具流。信号在事实发布后独立遍历，按逻辑步骤覆盖时间和分类。[信号发布](../../../../../internal/usage/usage.go#L1772) · [信号 UPSERT](../../../../../internal/usage/signals.go#L50)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。让同一记录的接受结果管住事件、工具和原生信号，增加增量与全新扫描对已接受信号时间和分类的断言。
- **T2-R5-F2** `[P2]` [antigravity.go:36](../../../../../internal/usage/antigravity.go#L36) — 摘要正常推进时，用量扫描重新解析已提交日志前缀。在同一 inode 上由 168 字节追加 168 字节，WAL 摘要的计数和时间同时推进。本轮实际解析 336 字节并准备偏移为 `[0,168]` 的两条记录。未观察到重复计费。
  - 用量通过包含摘要的组合身份判断游标可用性。摘要变化会把下一轮读入起点退回 0，违反健康追加的契约。[源身份计算](../../../../../internal/ingest/antigravity.go#L245)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。用独立的物理日志和归属连续性证明复用前缀，同时保持组合代次的发现及发布重验。回归断言只解析新增字节并准备新增偏移。

#### 🟢 优点

- **T2-R1-F1 保持闭合。** 首选日志拒读、损坏或发现后变更均保留既有双域结果并报告 `partial`。文件恢复后回到 `complete`。
- **T2-R1-F2 保持闭合。** 搜索纳秒顺序、等时稳定次序和未知时间置后通过。
- **T2-R2-F1 保持闭合。** 工具终态和完成时间可补入，旧状态和冲突的终态重放保持单行与已确认结果。
- **T2-R3-F1 保持闭合。** 重放同一步和首次出现的低序号步骤，在增量及全新索引中查询得到相同内容。
- **T2-R4-F1 已闭合。** 增量及全新扫描均只保留首次有效调用和工具。独立探针额外覆盖非零偏移。
- **T2-R4-F2 已闭合。** 同 inode 健康追加随 WAL 摘要更新时，正文及摘要时间均更新。独立审计的初扫、健康追加、步数回退、主转备、备转主的累计元数据删除数为 `0、0、1、2、3`。旧游标的重建范围限于目标来源。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，30 个产品文件的 SHA-256 为 `51707dad75862c9a6c9afd8ad8cfdeba8a573b42112a83f5ad2f207e9ec274c4`。复评起止和主控核对的指纹一致。
- 冷启动独立 Codex `gpt-6.2-astra`，`reasoningEffort=xhigh`，`serviceTier=priority`。指定命令通过 8 包的 29 个顶层测试。独立合成探针共 3 项，两个用量探针分别复现信号覆盖与前缀重放，会话探针通过。主控核对了信号发布和用量游标条件。
- 裁决为 `FAIL`，两项用量问题仍开放。复现后早停，全套、竞态及真实客户端验收未执行。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

同一切片已用完获批的第四次修复及复评，当前两项用量修复待授权。

## Round 6 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R6-F1** `[P2]` [antigravity.go:88](../../../../../internal/usage/antigravity.go#L88) — 工具终态重放覆盖已经验证的用户消息分类。步骤 4 的 12 个 input token 与 `read_file(tool-a, started)` 紧跟修复故障的用户输入，首扫分类为 `fault / debugging / investigation`。只追加同一步同一工具的 `completed` 记录后，增量和空库全扫的分类都变成 `none / conversation / exploration`。两种扫描均保留单一事件、工具和信号，工具终态正确。首次和终态记录的偏移分别为 60、316。
  - 终态响应会产生缺少新用户消息证据的信号，按同一逻辑步骤更新时把原始消息分类替换为 `none`。[信号 UPSERT](../../../../../internal/usage/signals.go#L50)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。已验证的消息分类在无新消息证据的重放中保留，工具终态仍可补入并驱动活动分类。增量和全扫回归均断言工具终态及分类结果。
- **T2-R6-F2** `[P2]` [scanruntime.go:1289](../../../../../internal/scanruntime/scanruntime.go#L1289) — Serving 已有可读快照时，原生冲突会在同一批次产生分域覆盖状态。首次读取步骤 4 的 `12 / run_command / fault` 正常。追加次日同一步的 `91 / manage_task` 并再次读取，core 和 sessions 对同一批次分别标为 `partial / complete`。空库读取完全相同的冲突日志时，两域均为 `partial`。
  - 已有 `SessionPrepared` 快照时走按域收尾路径，会话域只读取本域结果。完整分支已有原生来源失败共享逻辑。[快照条件](../../../../../internal/scanruntime/serving.go#L95) · [现有传播](../../../../../internal/scanruntime/serving.go#L369)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。让已有快照的刷新也传播原生来源失败，保持同批原生双域覆盖一致。使用一次成功发布、追加冲突、恢复来源三个阶段的回归。

#### 🟢 优点

- **T2-R1-F1 保持闭合。** 首选日志拒读、损坏及恢复的 Serving 回归通过，保留已验证数据。确认缺失后可采用合格备用日志。
- **T2-R1-F2 保持闭合。** 纳秒排序、等时稳定次序和未知时间置后通过。
- **T2-R2-F1 保持闭合。** 已有工具行保持单行，能补入合法终态及完成时间。
- **T2-R3-F1 保持闭合。** 同一步重放和首次出现的较低序号步骤在增量和空库全扫结果相同。
- **T2-R4-F1 保持闭合。** 发生冲突时，增量和全扫均保留偏移 60 的首次调用与工具。
- **T2-R4-F2 保持闭合。** 会话健康追加、摘要时间与标题更新、来源切换及旧游标恢复的回归通过。
- **T2-R5-F1 已闭合。** 被拒绝的冲突记录在两种扫描模式均保留首次有效信号。冲突只标为部分覆盖，增量保留已提交游标 299，空库游标保持 0。允许的终态重放另见本轮 F1。
- **T2-R5-F2 已闭合。** 仅解码新增的 168 字节并准备偏移 `[168]`，提交游标 336。两条已接受记录共 27 个 input token。首条事件、请求事实和信号的更新审计均为 0，原运行绑定保留。旧检查点、物理来源变化与发布前 WAL 再修改的回归通过。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，30 个产品文件的 SHA-256 为 `e5d840c1a170bd089412c7ede2cf273a999120c1ec7a99adea19962ed0e6da26`，复评起止与主控核对均一致。
- 冷启动独立 `gpt-6.2-astra` 使用 `reasoningEffort=xhigh` 及 `serviceTier=priority`。指定命令在 8 包命中 30 个顶层测试并退出 0。隔离探针复现以上两个阻塞，退出 1。主控对照了信号 UPSERT 和已有快照的双域收尾分支。复现后早停，全量及竞态测试未运行。
- 裁决为 `FAIL`，八项历史发现已闭合，本轮两个 P2 待修复。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

上次获批的合并修复及独立复评已完成，后续轮次或推进边界待用户决定。

## Round 7 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R7-F1** `[P2]` [antigravity.go:640](../../../../../internal/ingest/antigravity.go#L640) — 损坏的换行终止记录被收为已验证覆盖。正常发布两个原生来源后，将其中一个日志替换为有效 `CHECKPOINT` 与缺失 JSON 值和闭括号的 `PLANNER_RESPONSE`，两行均有换行。目标正文从 1 个命中变为 0，目标用量游标从 622 变为 72。两库与已发布 Serving 头仍对同一批次报 `complete`，历史用量和健康来源保留。
  - 首条已识别记录将 `recognized` 置真，后续未识别的完整行跳过语法检查并推进游标。主控对照了共享读取路径与完整行分支。
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。识别路径外的每条非空完整行须有效，坏行按来源读取失败重试。保留旧游标和正文，合法的未知记录与未完成尾行沿用原行为。回归覆盖目标损坏、健康来源和恢复后的双域覆盖。

#### 🟢 优点

- **T2-R1-F1、T2-R1-F2 保持闭合。** 首选日志拒读与恢复保护原所有者。搜索按实际纳秒时间排序且等时稳定。
- **T2-R2-F1、T2-R3-F1 保持闭合。** 工具终态可补入。重复步骤与首次出现的低序号步骤在两种扫描方式下查询一致。
- **T2-R4-F1、T2-R4-F2 保持闭合。** 冲突保留首次有效用量与工具。摘要正常变化仍可续读，源变化和旧游标按来源重建。
- **T2-R5-F1、T2-R5-F2 保持闭合。** 冲突不能覆盖首次信号。健康追加只解析新增 168 字节，旧检查点与代次变化按现有策略处理。
- **T2-R6-F1 已闭合。** 增量和全扫均保留原 `fault / debugging / investigation` 与信号时间，工具在同一行补入终态与完成时间。
- **T2-R6-F2 已闭合。** 冲突时空库与已有快照路径均发布同一批次的 `partial / partial`。核对了已接受正文和健康来源保留，恢复后双域均为 `complete`。原生会话侧失败也传播到 core，两个消费者均先释放流再等待对端。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，32 个产品文件的 SHA-256 为 `4b2de3dad44029a9b41cb474baccadd5c4b3af4058018e562b6abc6c52e2b6cd`，复评起止及主控核对一致。
- 冷启动独立 `gpt-6.2-astra` 使用 `xhigh` 与 `priority`。指定测试与两组针对性兼容测试分别通过 32、4、4 个顶层测试。独立七阶段探针的前六阶段通过，仅损坏替换阶段失败。复现后停止扩大验证。
- 裁决为 `FAIL`，十项历史发现已闭合，新增一个原生完整行损坏阻塞。全量、竞态及真实客户端验收未执行。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 8 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R8-F1** `[P2]` [antigravity.go:153](../../../../../internal/ingest/antigravity.go#L153) — 跨根交接时，仅有摘要的新来源过早清空已验证索引。隔离探针先通过 App 摘要和 195 字节 App 日志发布一个会话，再加入无 CLI 日志的同 ID 摘要。删除 App 摘要行后，App 日志内容仍在，FTS 命中由 1 变为 0、用量游标由 195 变为 0。历史用量保持一笔 12 input token，两库和 Serving 却对同一批次报告 `complete / complete`。
  - 当前发现从有摘要的根选日志，只剩 CLI 摘要时返回无日志来源，读取成功发布空快照。该分支绕开架构要求的三个获准根缺失核验。[仅摘要分支](../../../../../internal/ingest/antigravity.go#L204) · [空快照](../../../../../internal/ingest/antigravity.go#L532) · [清理契约](../architecture.md#21-原生来源与增量收敛)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。按同一缺失证明保护已验证的游标和 FTS。交接未完成或位置不可确认时保持旧结果和 `partial`，新日志通过准入或全部位置确认消失后再收敛。按现有契约保留首次仅有摘要的会话。

#### 🟢 优点

- **T2-R1-F1、T2-R1-F2 保持闭合。** 已验证所有者在暂不可读时受保护，搜索按瞬时排序并保留稳定等时次序。
- **T2-R2-F1、T2-R3-F1 保持闭合。** 单行工具终态补全，重复与低序号新增步骤在增量和全新 FTS 合流。
- **T2-R4-F1、T2-R4-F2 保持闭合。** 冲突只保留首次用量和工具，健康摘要推进时会话索引续读。
- **T2-R5-F1、T2-R5-F2 保持闭合。** 冲突不覆盖信号，追加只解析新字节，旧用量游标按来源修复。
- **T2-R6-F1、T2-R6-F2 保持闭合。** 工具完成保留工作分类，已有 Serving 快照条件下同一原生失败会使两域均为 `partial`。
- **T2-R7-F1 已闭合。** 在合法新记录之后追加或替换损坏完整行，重试均保留旧 FTS、事实、工具、信号和游标。健康来源推进。有效未知行可接受，未完成尾行待补换行后再提交，修复日志后双域恢复 `complete`。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，32 个产品文件 SHA-256 为 `77a1a35f7efee9ec57bcf4473d1865938407c12ad8c2e36c947ced434419ed19`，复评起止及主控核对一致。
- 冷启动独立 Codex `gpt-6.2-astra` 使用 `xhigh` 与 `priority`。切片定向测试退出 0，8 包命中 33 个顶层测试。两个独立探针分别退出 0 和 1，后者复现跨根摘要交接问题。主控核对了根筛选、空来源返回和共享缺失证明。
- 裁决为 `FAIL`，十一项历史发现已闭合，新阻塞复现后早停。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 9 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R9-F1** `[P2]` [serving.go:217](../../../../../internal/scanruntime/serving.go#L217) — 最后一条摘要消失后，仍在磁盘上的已验证日志从当轮覆盖分母中消失。隔离的两个原生会话首次发布双域 `complete 2/2`。只删除目标摘要后，两库和 Serving 同批报 `complete 1/1`，目标 FTS、双游标 192 和 12 input token 历史仍在。删除目标日志并损坏另一日志后，双域为 `partial 0/1`，目标游标及 FTS 清除，历史保留。
  - 发现从当前摘要枚举会话。用量库存将未确认消失的旧来源记入 `hidden`，Serving 接受的共同来源却只取自发现列表。[枚举](../../../../../internal/ingest/antigravity.go#L138) · [缺失判断](../../../../../internal/usage/usage.go#L911)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。既有已验证来源缺摘要而三根日志尚未证实消失时，纳入共同待重试库存并保留旧结果。合法后继或确证删除后收敛。回归覆盖分母和分子、两个域的同批回执、游标与 FTS，以及存在其他失败来源时的合规清理。

#### 🟢 优点

- **T2-R1-F1、T2-R1-F2 保持闭合。** 不可读及恢复保护原所有者，等时排序稳定。
- **T2-R2-F1、T2-R3-F1 保持闭合。** 工具终态单行补全，重复和低序号新增的 FTS 收敛。
- **T2-R4-F1、T2-R4-F2 保持闭合。** 冲突保留首次事实，摘要健康推进时会话续读。
- **T2-R5-F1、T2-R5-F2 保持闭合。** 冲突保留信号，健康追加只解析新增字节。
- **T2-R6-F1、T2-R6-F2 保持闭合。** 终态重放保留分类，已接受来源失败时同批双域均为 `partial`。
- **T2-R7-F1 保持闭合。** 损坏完整行保护旧状态，未知有效行与未完成尾部分别按约定处理。
- **T2-R8-F1 已闭合。** 有 CLI 摘要但旧 App 日志仍存的交接阶段保持双域 `partial`、FTS 和两域 195 字节游标。合法后继恢复更新，所有位置均确认无日志后清理已删来源并保留历史，新建纯摘要及重建保护回归通过。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，32 个产品文件 SHA-256 为 `b52ad09ec09abfbc205dba97a41f3fe54edff118e2916ca39c20bb0aefff0964`，复评起止和主控核对一致。
- 冷启动独立 Codex `gpt-6.2-astra` 使用 `high` 与 `priority`。指定定向命令退出 0，8 包命中 37 个顶层、21 个子测试。隔离的最后一条摘要探针退出 1，唯一失败断言为两域覆盖状态。主控对照枚举、用量隐藏项和 Serving 接受库存路径。
- 裁决为 `FAIL`，十二项历史发现已闭合，剩余 T2-R9-F1。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 10 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 8/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

- **T2-R10-F1** `[P2]` [usage.go:665](../../../../../internal/usage/usage.go#L665) — 三根缺失判定与清理提交之间恢复原日志，造成两域当前状态分裂并高报完整覆盖。隔离探针先发布两个 App 会话。只删除目标最后一条摘要时得到 `partial 1/2`，双游标保留 191 字节及 1 个 FTS 命中。把目标日志暂移以进入清理计划，再在消费计划前恢复同 inode 同内容。两库和 Serving 对同批报 `complete 1/1`，用量游标被停用，会话游标和 FTS 仍在。历史 12 input token 保留，健康会话的第二个事件正常入库。当天和跨日分批子用例均复现。
  - 共同库存以规划时缺失判断省略目标。用量直接消费 `Removed` 并停用游标，会话在实际删除前复核并保留目标，两域最后仍按只含健康来源的库存发布。[共同准入](../../../../../internal/ingest/ingest.go#L210) · [用量停用](../../../../../internal/usage/usage.go#L2386) · [会话重验](../../../../../internal/session/session.go#L1137)
  - **处置** `-> open`，由 `ad-antigravity-support-t2` 承接。已验证原生来源的删除判定在两域共享，停用游标和发布前核对缺失证明。证明失效时保留两域已验证状态，纳入同批待重试分母或重新接受计划再发布。验收为 `partial 1/2`，健康来源追加仍可提交。

#### 🟢 优点

- **T2-R1-F1、T2-R1-F2 保持闭合。** 暂不可读时保留原所有者，纳秒排序稳定。
- **T2-R2-F1、T2-R3-F1 保持闭合。** 工具单行补全，重复和此前未见的低序号步骤在增量与全新扫描中收敛。
- **T2-R4-F1、T2-R4-F2 保持闭合。** 冲突只保留有效用量和工具，健康摘要更新支持会话续读。
- **T2-R5-F1、T2-R5-F2 保持闭合。** 冲突保留首次信号，健康追加只解析新增用量。
- **T2-R6-F1、T2-R6-F2 保持闭合。** 终态重放保留分类，已接受原生来源失败时同批覆盖为双域 `partial`。
- **T2-R7-F1、T2-R8-F1 保持闭合。** 损坏完整行与未确认删除的摘要交接保留旧状态，合法恢复及三根确认缺失场景通过。
- **T2-R9-F1 原始场景闭合。** 旧日志持续存在时两条 Serving 路径均为双域 `partial 1/2`。目标确证删除时即使同伴失败仍清理并保留历史。清理后孤立日志不重新准入，合法后继与同伴恢复达到 `complete 2/2`。删除证明失效的竞态见本轮 F1。

#### 📝 总结

- 候选绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，32 个产品文件 SHA-256 为 `5d635b44e6574f3418119ef61a0a6c833b56a4b0a0466d9057271fdb8e7e73d9`，复评起止及主控核对一致。
- 冷启动独立 Codex `gpt-6.2-astra` 使用 `xhigh` 和 `priority`。八包过滤器退出 0，命中 40 个顶层和 23 个子测试。外部隔离探针退出 1，`settled` 和 `rebatched` 均仅在提交前恢复的断言失败。主控核对了两域清理代码。
- 裁决为 `FAIL`，十三项历史发现闭合，新阻塞复现后早停。全量、竞态及真实客户端验收未执行。
- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-native-sources

## Round 11 — 2026-12-02

### 📋 代码复评报告：Antigravity 原生来源（Slice 2）

📊 综合评分 9/10

✅ 结论: PASS

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（必须关闭才能通过）

无。

#### 🟢 优点

- **T2-R1-F1、T2-R1-F2 保持闭合。** 首选来源拒读时保留旧数据，确认缺失后才采用合格备用。搜索按实际纳秒时刻排序并保留等时次序。
- **T2-R2-F1、T2-R3-F1 保持闭合。** 单行工具可补全终态，重复和此前未见的低序号步骤在增量和全扫中得到一致 FTS。
- **T2-R4-F1、T2-R4-F2 保持闭合。** 冲突保留首笔有效用量与工具，健康摘要推进时会话可续读。
- **T2-R5-F1、T2-R5-F2 保持闭合。** 被拒绝的冲突记录保留首笔信号，健康追加只解析新增用量，旧游标按来源修复。
- **T2-R6-F1、T2-R6-F2 保持闭合。** 终态重放保留已验证的用户消息分类，已接受的原生来源失败在已有 Serving 快照时仍传播到同批双域。
- **T2-R7-F1、T2-R8-F1 保持闭合。** 损坏完整行保留旧游标、FTS 和事实，健康同伴可推进。跨根纯摘要交接保护旧日志，合法后继接手。
- **T2-R9-F1 保持闭合。** 最后摘要消失而原日志仍在时，已验证来源仍计入覆盖分母。
- **T2-R10-F1 已闭合。** 已有快照与跨日分批均通过。两库写入后、提交前恢复原日志触发回滚，双游标、FTS 和 12 input token 保留，健康同伴仍可推进。重新接受的库存、回执和 Serving 头均为 `partial 1/2`。恢复有效摘要使当轮两域均为 `partial 0/2`，重新发现日志后恢复 `complete 2/2`。三个根确证缺失且同伴损坏时，两域清理目标当前数据并保留历史，结果为 `partial 0/1`。孤立备用不重新准入，有效 CLI 后继恢复索引和历史累计。[联合清理](../../../../../internal/scanruntime/antigravity_cleanup.go#L33) · [提交前复核](../../../../../internal/ingest/antigravity.go#L745)

#### 📝 总结

- 独立复评绑定到 `HEAD=f54e90a73593ffb725d8cee5cff51698ee084017`，33 个产品文件 SHA-256 为 `a503227aa01574473a964bd1d0fd2c41e8430d6c6d34a965c88f622448fba36d`，起止及主控核对一致。冷启动 Codex `gpt-6.2-astra` 使用 `xhigh` 与 `priority`。
- 八包指定过滤器命中 42 个顶层测试、含子测试共 68 项，退出 0。独立提交边界、生命周期、写锁和六项非原生对照均退出 0。实现候选的 57 个顶层、64 个子测试通过，`make vet`、隐私门禁、CLI 构建和差异检查通过。
- 两库写入后取消可回滚。独立写锁探针设置 100 ms 截止时间，实际约 5.031 秒返回 `context deadline exceeded`，与 SQLite busy timeout 一致。解锁后重试成功，连接无遗留附加库。验收覆盖运行中回滚与重试。最后采样后外部文件仍可变化，两个 WAL 文件的主机崩溃恢复遵循 SQLite 的附加库边界。[连接配置](../../../../../internal/store/store.go#L42) · [SQLite ATTACH](https://www.sqlite.org/lang_attach.html)
- 裁决为 `PASS`。十四项发现均已闭合。全量 Go、race 和真实客户端验收按任务 9 与操作者门禁收口。
- **Completion gate**: `VERIFIED 3/3`。Neo4j 标准门禁对上述产品候选返回合同、测试、独立复评均通过。按用户授权逐条回读 4 个节点和 6 条关系，内容、身份与端点一致。

#### 任务检查点

- **提交建议** 将上述候选的原生采集、索引、联合覆盖和定向测试，同本评审记录和任务矩阵一起作本地 SSH 签名提交。
- **推送建议** 以另行授权的远端范围和精确提交验证为准。

#### 下一步指令

开发：antigravity-support / agy-observation-views
