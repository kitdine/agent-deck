---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: tree-projection
---

# tree-projection 评审记录

## Round 1 — 2026-12-08

### 📋 独立代码评审

📊 综合评分 6/10（60/100）

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-tree-projection-review-01`。Claude Code 在独立冷上下文评审，实际模型 Claude Opus 5.5，派发 effort 为 xhigh。工作树 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，任务 #1+#2 的 40 文件清单 `b2af05f4531431f55f6c4626c80bf89df2fe1be2e375d6fb956f494d07cab05f`。独立评审在 `782fbcbd9f8b0170824b11bbfd270c150539d88a` 归档上应用已通过的 #1 补丁及纯 #2 补丁 `ad0867749a28bf6334a1009ef0c10cf687b4295be42ad0128e0e010a895f7550`，合成清单 `2cd5a2c2b6210e4eba68e8d549da5810dd314eebbb29c7015270b9df2d2b74a1` 与送审值一致。首次发送本任务时的设计及前置代码评审指纹均吻合。

### 🔴 待修复发现

**TPR-R1-F1 · P1 · open**。只有 OTel 遥测索引、没有 rollout 的 Codex 辅助会话失去按原分类入选范围的行为。基线 codex-otel-tui-background-v1 将合格遥测会话归入 Auxiliary。ReadIndexSnapshot 把这类来源也视作等待 rollout 类型角色的行。BuildTree 对其产生 session_tree_reindex_required，sessionorigin 的 assemble 找不到根而取 ClassUnknown，导致 Work 返回了 codex/bg-1。

独立评审在 782+#1 及 782+#1+#2 上分别运行同一条未变的回归：

```bash
scripts/run-go-test.sh ./internal/sessionorigin -run '^TestScopesPartitionTheCanonicalSet$'
```

前者通过，后者退出 1。后者的 Work 选集为 codex/bg-1、codex/bg-2、claude/c-1、codex/x-1、claude/bg-1；基线排除第一项。codex/bg-2 有显式 Work override，两者可在同一夹具区分。代码还显示，误判可能使 Work 的 SessionFilter 纳入辅助会话，桌面遗漏 Auxiliary 根，并对本来不能靠重建产生 rollout 证据的来源持续报告部分覆盖。这些桌面影响待专门断言，未在本轮分别运行。

关闭条件：允许只有遥测的会话按有效分类及 override 选择，并在对应桌面根集保留；不为该来源凭空增添树边、重建告警或根覆盖缺口。真实旧 rollout 缺少角色证据时保留原有覆盖语义。保持上述既有测试及其期望，在 TestCodexSessionTree 名下补入 Work、Auxiliary、All、Work SessionFilter 和桌面覆盖的判别测试。修复后通过项目包装器无名称过滤运行四个受影响包。

### 证据与后续范围

准确的 782 合成候选运行 `scripts/run-go-test.sh ./internal/session ./internal/sessionorigin ./internal/usage ./internal/desktop -run '^TestCodexSessionTree'`，四包均通过，11 个顶层用例及 3 个子用例通过。该筛选未包含上面的既有回归。静态核对了客户端限定的树键、环与缺父处置、迭代图遍历、根选集、两库版本冲突重试和索引代参与桌面缓存失效。

独立评审止于已复现的阻塞。下一轮仍须检查用量读取与 #1 的三个重叠文件，独立复核分项计价、空页与零额、Guardian 可空字段、每根平均和桌面样例、批量读取成本、无索引路径，以及来源角色发生变化时是否清除旧代事实。真实历史副本和全仓验证归后续任务。

CEv1 对本次内容状态 `5180c656330ddc81b221e7c40e64202540e5fb80c9b1778f3b726377284471fa` 返回 FAILED。直接失败证据归 scope_compatibility，其他准则尚无完整独立结论。

## Round 2 — 2026-12-08

### 📋 独立冷代码复评

📊 综合评分 7/10（70/100）

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-tree-projection-rereview-02`。Claude Code 在独立冷上下文复评，实际模型 Claude Opus 5.5，派发 effort 为 xhigh，作者为 Codex。送审工作树 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，45 文件清单 `f2450fbede9829d009c8c630d476e62a7929f0dafd1a7626242cefb41249663c`，评审前后各复算一次均一致。独立候选在 `782fbcbd9f8b0170824b11bbfd270c150539d88a` 归档上先应用已通过的 #1 补丁，再应用纯 #2 补丁 `20553f3ff15ca8ec440e7767519c54ca4c14570691a07cb03d5e18e416adb33d`（30 文件），合成清单 `e5bc4c566a9c6c7a8c653e501e96d3cfd1ea1512aa22a455d6a0bc2d1b0bc5d4` 与送审值一致。#1 与 #2 的重叠文件为 `internal/usage/request_pricing.go`、`session_usage.go`、`usage.go`。

### 逐项处置

- TPR-R1-F1：closed。`ReadCoreTree` 在同一事务内从 `telemetry_sessions` 读取 `source_kind=codex-otel-background` 的遥测所有权标记；只有在不存在文件副本且没有冲突时，`BuildTree` 才把该会话设为独立根。override、List/Search、SessionFilter 和桌面根集都保留这类会话，没有新增树边或重建告警。`TestScopesPartitionTheCanonicalSet` 所在文件与 782 逐字节相同，无筛选运行通过。
- TPR-R2-F1：新发现，P1，open。

### 🔴 待修复发现

**[internal/usage/session_tree.go:104] TPR-R2-F1 · P1**

#2 在用量读路径末尾新增两库同代校验 `usageTreeRead.verify`，版本向量一变就返回 `store.ErrUsagePartitionChanged`。调用点 `usage.go:4425`（Stats）、`session_tree.go:515`（ReadSessionRows，即 Sessions）、`session_usage.go:198`（SessionUsagePage/Summary）、`projected_events.go:88` 与 `:275`（Presentation）及其上游都没有重试，也不降级为部分状态。`usage`、`cmd/agentdeck` 和 `desktop` 中没有代码处理该错误。会话索引的 `session_metadata`/`session_sources` 写入经触发器推进会话库 revision，核心库的 `settings`、用量派生表和 `usage_request_facts` 写入推进 `UsageRevision`，因此普通扫描提交恰好落在读取期间时命令即失败。

影响：`usage stats` 与 `usage sessions` 不带 client 时也读树，只用 Claude 的用户同样受影响，违背需求「保留非 Codex 行为」；会话 TUI 的 Tokens 页失败；桌面 `loadUsage` 把任何错误映射为 `usage_unavailable`。架构要求两库读取复用当前版本向量与重试设施，冲突时返回现有可重试或部分状态；现有重试设施是 `sessionorigin` 的 `MaxSelectionRetries=2`，usage 侧没有复用。数据不会损坏。

最小反例（评审副本中的临时探针，不属于候选）：一个状态根含核心库与会话库，2 小时窗口内 20,000 条 Codex `usage_events`，没有其他写者。静默时 `Stats` 约 0.74 s 成功，`SessionUsageSummary` 成功。读取进行到约三分之一时，对会话库提交一次 `UPDATE serving_generation SET revision=revision+1`，两者都返回 `usage partition changed during derivation`；同一探针在纯 782 上两者都返回 nil。每 2 ms 提交一次时，`Stats`、`ReadSessionRows`、`SessionUsageSummary` 各 0/10 成功。完整 Presentation 在一次提交下未失败，因为其校验窗口只覆盖事件读取；暴露机制相同，属静态结论，本轮未复现。

关闭条件：

1. 不带调用方 Generation 的读取在向量变化时整体重读并有上限，覆盖 Stats、ReadSessionRows/Sessions、SessionUsagePage/Summary、Presentation/ProjectedPresentation；上限与 `sessionorigin.MaxSelectionRetries` 同级。超过上限才返回现有可重试错误或带稳定原因的部分结果，任何情况下不混用两代数据。
2. 调用方显式传入 Generation 且不匹配时仍返回 `ErrUsagePartitionChanged`，保持 `session_tree_test.go:309` 的既有期望。
3. 在 usage 包提供类似 `beforeSelectionVerify` 的注入点。对上述每个入口，分别在读树与 verify 之间注入一次核心 revision 提交和一次会话索引提交，断言成功且数值等于静默读取；另加一个持续变化的用例，断言有界结果。既有用例和期望不改。
4. 修复后通过项目包装器无筛选运行四个受影响包。

### 证据与后续范围

`scripts/run-go-test.sh ./internal/session ./internal/sessionorigin ./internal/usage ./internal/desktop` 无名称筛选，HOME、TMPDIR、GOCACHE 均为隔离目录，Darwin 25.6.0、go1.27.4 darwin/amd64，退出 0：session 193、sessionorigin 82、usage 354、desktop 120 通过，2 项 profiling 用例因未配置隔离 state/report 跳过。

作者环境 desktop 的三项失败（`TestCanonicalFixturesAreReproducibleProducerOutput`、`TestSubscriptionProjectionPinnedBeforeClock`、`TestSubscriptionServingOverlay`）来自运行环境：`subscription.projection` 为 null 当且仅当 BootStamp 取不到，BootStamp 依赖 `sysctl kern.bootsessionuuid`，相关代码与 782 相同。用 `sandbox-exec` 只拒绝这一个 sysctl 时，三项在纯 782 和候选上都失败且报错与作者日志一致；不拒绝时两者都通过。不是产品回归。

已独立核对并通过的部分：SELF、DESCENDANTS、GUARDIAN 三项互斥且 TOTAL 为三者之和；有缺口时的 null 与 partial 边界；不可计量事实在模型过滤和分页之前进入对应分块，空页保留 envelope 告警；关系图在最终计价事务内读取；非追加重读先清除旧角色与父边；桌面样例独立复算与断言一致（Work/All 900,000 ms、2 根、平均 150 token 与 $0.30，项目溢出 14 根 13 项目）。

未审范围：race、全仓、cmd 包、真实 2226 文件副本、Swift/Widget 未运行；完整 Presentation 和派生缓存刷新未在并发下实测；每次读取全量会话索引元数据与用量游标 JSON 的真实规模成本未测量。CLI 层样例、JSON 中 guardian null 与 scope 的实际输出、`session show` 由调用方设置 `TreeScope` 留给 terminal-and-json。

本轮未向 CEv1 写入 45 文件候选的失败记录；候选将因修复改变，门禁在 R3 候选上重新查询。

### 下一步指令

修复：codex-session-tree-attribution / tree-projection

## Round 3 — 2026-12-09

### 📋 独立冷代码复评

📊 综合评分 7.8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-tree-projection-rereview-03`。Antigravity 在独立冷上下文复评，实际模型 Gemini 4 Neon，thought level 为 high，本轮修复的作者是 Claude Code。送审工作树 HEAD `fb9d152fe0a2ac914c1ddb8b69df050895a4069f`，以下 blob 在评审前后两次核对均一致：

- `internal/usage/session_tree.go` `cc070dbe6bc006fc3b913866cf7f27bc75eb9d18`
- `internal/usage/usage.go` `d037308b0ad2b7abb0df8f0f7b86a39167eaacd8`
- `internal/usage/session_usage.go` `4328591adefed024c2884d1fb91ad13f04779cf5`
- `internal/usage/projected_events.go` `dbeee4f939709dbb0a5c7226a273a5b468700ec3`
- `internal/sessionorigin/selection.go` `aa8d108193b5e061f36e6d1c460adc86b0d78a3a`
- `internal/usage/session_tree_reread_test.go` `6bea8853065eca8e95e404963e61007085b48f68`

### 上一轮发现的处置

- **TPR-R2-F1 · P1 · 已关闭**。四条关闭条件都满足：
  1. 有界整体重读覆盖全部入口。`internal/usage/session_tree.go:107-127` 定义 `MaxTreeReadRetries = 2` 和 `rereadTree`，覆盖 `Stats`、`ReadSessionRows` 与 `Sessions`、`SessionUsagePage` 与 `SessionUsageSummary`、`Presentation`、`ProjectedPresentation`、`TodayPresentation`。全仓检索没有遗漏的 `verifyTree` 读路径。每次尝试重开 `openPricingRead`、重读树并新建累加器，超出上限后返回零值与 `store.ErrUsagePartitionChanged`，不混用两代数据。
  2. 显式钉住代的读取仍然拒绝跟随新代。`internal/usage/session_tree_test.go:309` 未改并通过，新增 `TestCodexSessionTreePinnedReadNeverFollowsAMovedVector`。
  3. `Service.beforeTreeVerify` 提供注入点。`session_tree_reread_test.go` 对 8 个入口分别注入单次核心提交与单次会话索引提交，断言结果与提交后静默读取逐字段相等；持续变化时在 `MaxTreeReadRetries+1` 次后返回错误与零值。既有测试和期望未改。
  4. 四包无筛选运行全部通过。

### 🔴 待修复发现

- **TPR-R3-F1 · P2 · open**。位置：`internal/usage/usage.go:4096-4437`、`internal/usage/session_tree.go:467-564`、`internal/usage/session_usage.go:119-209`、`internal/usage/projected_events.go:74-99`。
  - 问题：两库同代校验 `verifyTree` 放在整段事件扫描、逐事件计价、工具调用查询与排序的最末尾，冲突窗口随事件数增长。20,000 事件下静默耗时为 `Stats` 2.04 秒、`ReadSessionRows` 1.35 秒、`Presentation` 4.21 秒、`TodayPresentation` 1.76 秒。`openPricingRead` 开启的 `read.tx` 是只读快照事务，`readTree` 结束时立即校验通过后，核心快照与内存中的树已是同代；之后的读取只走 `read.tx`，不需要把计价与排序纳入冲突窗口。
  - 影响：在真实写入节奏下，包括首次导入、本次 `ParserVersion=12` 触发的全量 Codex 重扫与 `usage rebuild`（`internal/usage/source_pipeline.go:20-21` 的 `writeTxRows=512`、`writeTxTime=25ms`），以及 20,000 事件库上每秒一次的后台提交，`Stats`、`ReadSessionRows`、`Presentation`、`TodayPresentation` 高频耗尽 3 次尝试并返回 `store.ErrUsagePartitionChanged`，桌面映射为 `usage_unavailable`。782 基线在同等并发写入下全程成功。
  - 关闭条件：
    1. 把两库同代校验前置到 `readTree` 刚完成时，保持 `read.tx` 开启供后续只读查询复用；校验失败时立即回滚并重试轻量的快照捕获。覆盖上述全部入口，`ProjectedPresentation` 增量路径保持既有的 `CheckUsagePartitions` 与 `CheckUsageProjectionMetadata` 语义。校验通过后到事务结束之间不重开第二份会话索引读取，不混用两代数据。
    2. `beforeTreeVerify` 注入点保留在 `readTree` 与 `verifyTree` 之间，`session_tree_reread_test.go` 的既有断言继续全部通过。
    3. 复核并发写者探针：20,000 事件规模下每 250 毫秒到 1 秒提交，以及真实 `usage.Service.Scan` 导入期间，这些入口的成功率显著恢复，且不出现跨代混用；四包无筛选测试通过。
- **TPR-R3-F2 · P3 · open**。位置：`internal/usage/session_tree.go:138-150`。`usageTreeRead.verify` 在 `store.VerifyServingGeneration` 返回任何错误时都改报 `store.ErrUsagePartitionChanged`。调用方 `ctx` 取消或超时时，五个入口都把 `context.Canceled` 误报为分区变化。关闭条件：`ctx.Err() != nil` 时返回 `ctx.Err()`，并在 `session_tree_reread_test.go` 增加取消上下文的断言。
- **TPR-R3-F3 · P3 · open**。位置：`internal/usage/session_tree.go:450-475`、`564-566`。带显式 `options.Generation` 的 `ReadSessionRows` 在首轮 `readTree` 处代匹配、`verifyTree` 前向量推进时，会触发第二次完整的 `openPricingRead` 加 `readTree`，只为在第二次尝试返回 `store.ErrUsagePartitionChanged`。结果没有错，但多做了一整套双库重读。关闭条件：钉住代的读取在首轮发现向量移动时直接返回错误，并在 `TestCodexSessionTreePinnedReadNeverFollowsAMovedVector` 断言只发生一次读尝试。

### 其他核对结论

- 四组入口都把 `defer read.tx.Rollback()` 放在单次尝试函数内，`readTree` 读完会话索引立即关闭。探针在耗尽重试及整轮并发压测后核对 `DB.Stats().InUse == 0`，没有事务或连接泄漏。
- `internal/sessionorigin/selection.go:21` 改为引用 `usage.MaxTreeReadRetries`，值仍为 2，没有循环依赖。
- 任务 `rollout-attribution` 的重叠文件没有回归：`internal/usage/request_pricing.go` 本轮未改，`usage.go` 与 `session_usage.go` 的改动只限 `beforeTreeVerify` 字段与 `rereadTree` 包装。

### 证据

环境：go1.27.4 darwin/amd64，Darwin 25.6.0，在复制出的独立临时目录运行，HOME、TMPDIR、GOCACHE 均隔离。探针与变异都在隔离副本中进行，用完已删除。

| 对象 | 命令或场景 | 结果 |
| --- | --- | --- |
| 候选副本 | `scripts/run-go-test.sh -v ./internal/session ./internal/sessionorigin ./internal/usage ./internal/desktop` | 退出 0；顶层通过数依次为 192、82、355、120，`internal/desktop` 跳过 2 项，无失败 |
| 2,000 事件，每 25 毫秒提交 | 并发写者探针 | `Stats` 0/10，`ReadSessionRows` 0/10，`Presentation` 3/10，`TodayPresentation` 3/10 到 4/10 |
| 2,000 事件，每 100 毫秒提交 | 并发写者探针 | `Stats` 6/10，`ReadSessionRows` 6/10 到 9/10，其余 10/10 |
| 20,000 事件，每 250 毫秒提交 | 并发写者探针 | `Stats`、`ReadSessionRows`、`Presentation`、`TodayPresentation` 均 0/3 |
| 20,000 事件，每 1 秒提交 | 并发写者探针 | `Stats` 0/3 到 1/3，`ReadSessionRows` 1/3，`Presentation` 与 `TodayPresentation` 3/3 |
| 20,000 事件，每 2 秒提交 | 并发写者探针 | 全部 3/3 |
| 已有 2,000 事件，真实 `usage.Service.Scan` 导入 80 个文件 | 并发写者探针 | `Stats`、`ReadSessionRows`、`Presentation` 均 0/1 |
| 已有 20,000 事件，真实 `usage.Service.Scan` 导入 80 个文件 | 并发写者探针 | `Stats` 0/1，耗尽 3 次尝试用时 6.8 秒 |
| 六项变异 M1 到 M6 | `scripts/run-go-test.sh ./internal/usage -run '^TestCodexSessionTree(UsageReads\|PinnedRead)'` | 每项退出 1，均有对应用例失败 |

探针中的失败全部是 `store.ErrUsagePartitionChanged`。`SessionUsageSummary` 在各场景几乎全部成功。`ProjectedPresentation` 热路径在核心写入下的失败来自 782 基线既有的分区校验，不归为本轮回归。

### 未审范围

没有运行 `-race`、全仓测试、`./cmd/agentdeck`、真实历史副本、Swift 与小组件构建和原生桌面验收。本轮失败没有写入 CEv1，门禁留待修复后的候选重新查询。

## Round 4 — 2026-12-09

### 📋 独立冷代码复评

📊 综合评分 9.2/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-tree-projection-rereview-04`。Antigravity 在独立冷上下文复评，实际模型 Gemini 4 Neon，thought level 为 high，本轮修复的作者是 Claude Code 的 Claude Opus 5.5。送审工作树 HEAD `fb9d152fe0a2ac914c1ddb8b69df050895a4069f`，以下 blob 在评审前、隔离副本中与评审后三次核对均一致：

- `internal/usage/session_tree.go` `add7d36815c6fb8db54451b4d628611ab50aac78`
- `internal/usage/usage.go` `04a593929b452fb40b3eef6a97ee8652c95c5b12`
- `internal/usage/session_usage.go` `c5f6c787155d5173323a9b4e433bc8716a7581d4`
- `internal/usage/projected_events.go` `138aa04e62e67fba7e13fce292c236d5ec8f97ae`
- `internal/usage/session_tree_reread_test.go` `476662783a97d72df7cdf2a3119d976cfb337eb9`
- `internal/sessionorigin/selection.go` `aa8d108193b5e061f36e6d1c460adc86b0d78a3a`，本轮未改

没有 P1、P2 或 P3 发现。

### 上一轮发现的处置

- **TPR-R3-F1 · P2 · closed**。两库同代校验前置到 `readVerifiedTree`（`internal/usage/session_tree.go:142-154`），在全部入口生效（`usage.go:4099`、`session_tree.go:512`、`session_usage.go:120`、`projected_events.go:74` 与 `255`）。
  1. 快照固定时刻：vendored `modernc.org/sqlite` 的 `tx.go:19-32` 对只读事务发出延迟的 `begin`，两库都启用 WAL。`openPricingRead`（`request_pricing.go:201-236`）的第一条语句在 `212` 行，执行时固定核心库快照，早于 `readTree`；之后的查询都在同一事务上执行。
  2. 校验之后没有跨连接读取：逐入口核对，`Stats`、`ReadSessionRows` 与 `Sessions`、`SessionUsagePage` 与 `SessionUsageSummary`、`Presentation`、`TodayPresentation` 以及 `ProjectedPresentation` 的只读路径，校验通过后只读 `read.tx` 和已加载到内存的数据。`signals_batch.go` 在 `presentationInputs` 返回后另查数据是 782 基线既有的结构，本专题没有改这个文件，也不会让上述入口混用两代数据。
  3. 会话索引那一半：核心快照先固定，会话索引快照后固定，校验再读两库的实时版本。`serving_generation.revision` 单调递增，校验通过即说明从捕获到校验之间两库都没有提交，捕获的那一对就是同代。
  4. 增量路径保持 782 基线的 `CheckUsagePartitions`、`CheckUsageProjectionMetadata` 顺序，之后才是 `readVerifiedTree`。`usage_derived_partitions` 不在 `serving_generation` 的触发器表集合里，分区操作不会推高用量版本。
- **TPR-R3-F2 · P3 · closed**。`usageTreeRead.verify`（`session_tree.go:178-193`）只在向量移动时返回 `errTreeMoved`；上下文已结束时返回 `ctx.Err()`；其他校验失败包装后原样返回，不重试，不报成分区变化。瞬时的 `SQLITE_BUSY` 现在直接向上返回，与 782 基线一致：基线的 `internal/sessionorigin/selection.go:251-254` 对校验错误同样立即返回，`openPricingRead` 与普通查询也直接返回。
- **TPR-R3-F3 · P3 · closed**。`verifyTree`（`session_tree.go:159-173`）在有钉住代时，向量不匹配或移动都直接返回 `store.ErrUsagePartitionChanged`，不再做第二次读取。`beforeTreeVerify` 移到钉住代比较之前，没有改变既有测试的含义。

### 测试有效性

- `TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration`（`session_tree_reread_test.go:153-187`）在校验通过后、事件扫描前注入核心或索引提交，对 8 个入口乘两种写者断言只尝试一次、结果等于提交前、且提交本身会改变静默结果。
- `TestCodexSessionTreeUsageReadsReturnTheCallerCancellation` 与 `TestCodexSessionTreeUsageReadsReportAnUnreadableVectorAsItself` 覆盖 8 个入口的取消透传、不可读向量透传、零值返回与恢复后可读。
- 既有测试的期望没有改，只把 `rereadEntries()` 拆成委托 `rereadEntriesWith`。

### 残留现象的归因

- `ProjectedPresentation` 的可写增量路径在核心写入下 0/5，报 `store.ErrUsagePartitionChanged`，树校验次数为 0。对照 `git show 782fbcbd:internal/usage/projected_events.go`，`PublishUsagePartition`、`CheckUsagePartitions` 与 `CheckUsageProjectionMetadata` 与基线逐行一致。20,000 事件的当日分区重建约 1.6 秒，长于 250 毫秒的写入间隔，写者在重建期间把分区再次标脏，发布时影响行数为 0。错误发生在 `readVerifiedTree` 之前，属于 782 既有的增量分区协议行为，不是本轮回归。桌面实际使用的只读路径在同样负载下 5/5 成功。
- 作者探针里出现过一次 `SQLITE_BUSY`，本轮探针 297 次并发提交、90 次入口读取中没有复现。可能的来源有两处，都不是本轮引入：`VerifyServingGeneration` 沿用基线的只读连接池，其 `busy_timeout` 为 20 毫秒；或可写增量路径的分区写语句与写者的锁竞争。

### 证据

环境：go1.27.4 darwin/amd64，Darwin 25.6.0。运行验证、变异与探针都在不含 `.git` 的独立短路径临时副本中完成，HOME、TMPDIR、GOCACHE 均隔离，用后已删除，候选工作树没有改动。

| 对象 | 命令 | 结果 |
| --- | --- | --- |
| 候选副本 | `scripts/run-go-test.sh -v ./internal/usage -run '^TestCodexSessionTree'` | 退出 0；10 个顶层测试、67 个子测试通过 |
| 候选副本 | `scripts/run-go-test.sh ./internal/sessionorigin ./internal/desktop` | 退出 0；`internal/desktop` 跳过 2 项 profile 用例 |
| M1：`readSessionRows` 的校验挪回事件扫描之后 | `scripts/run-go-test.sh ./internal/usage -run '^TestCodexSessionTree'` | 退出 1，没有 `build failed`；`--- FAIL: TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration` |
| M2：上下文取消时返回分区错误 | 同上 | 退出 1，没有 `build failed`；`--- FAIL: TestCodexSessionTreeUsageReadsReturnTheCallerCancellation`，8 个入口全部失败 |
| M3：钉住代读取在向量移动后重读一次 | 同上 | 退出 1，没有 `build failed`；`--- FAIL: TestCodexSessionTreePinnedReadNeverFollowsAMovedVector` |
| M4：不可读向量改报向量移动 | 同上 | 退出 1，没有 `build failed`；`--- FAIL: TestCodexSessionTreeUsageReadsReportAnUnreadableVectorAsItself`，8 个入口全部失败 |

并发写者探针：20,000 事件，独立写者连接每 250 毫秒提交一次。核心写入轮 155 次提交，索引写入轮 142 次提交。

| 入口 | 核心写入轮 | 索引写入轮 | 混用两代 |
| --- | --- | --- | --- |
| `Stats` | 5/5 | 5/5 | 0 |
| `ReadSessionRows` | 5/5 | 5/5 | 0 |
| `Sessions` | 5/5，其中 1 次重试后成功 | 5/5 | 0 |
| `SessionUsagePage` | 5/5 | 5/5 | 0 |
| `SessionUsageSummary` | 5/5 | 5/5 | 0 |
| `Presentation` | 5/5 | 5/5 | 0 |
| `TodayPresentation` | 5/5，其中 1 次重试后成功 | 5/5 | 0 |
| `ProjectedPresentation` 可写增量路径 | 0/5，见上文归因 | 5/5 | 0 |
| `ProjectedPresentation` 只读路径 | 5/5 | 5/5，其中 1 次重试后成功 | 0 |

两轮结束后各连接池在用数为 0，写者没有出错，没有出现 `SQLITE_BUSY`。

### 未审范围

没有运行 `-race`、全仓测试、`./cmd/agentdeck`、真实历史副本重放、Swift 与小组件构建和原生桌面验收。`./internal/session` 与 `./internal/usage` 整包本轮没有重跑：作者在本轮候选上跑过四包无筛选，评审在上一轮候选上跑过。

### 门禁

主控在本轮 PASS 后登记 CEv1：WorkUnit `urn:cev1:github.com/kitdine/agent-deck:work-unit:codex-session-tree-attribution:tree-projection`，内容状态 `urn:cev1:github.com/kitdine/agent-deck:content-state:d531ebe519002236b292c474360202404a95a693a22f26c9d83a8ce93b5f939c`。摘要按既有配方计算：HEAD `fb9d152fe0a2ac914c1ddb8b69df050895a4069f` 加 46 个未提交的非文档路径的「路径、blob、SHA-256」清单，清单自身的 SHA-256 为 `bde20bbc05badc2ebc0ca0a8275f2ed1a7f5d9ddd8ea33531b668d0b6e13e7a9`。五项必需判据都有绑定该状态的通过证据，门禁查询结果为 VERIFIED。全量套件与 `-race` 没有在这一内容上运行，CI 只在 PR 与 main 上触发，留到开 PR 时。
