---
status: active
topic: telemetry-settlement-contention
subject: indexed-source-evidence
---

# indexed-source-evidence 任务评审

候选是分支 `t3/telemetry-settlement-contention` 在 HEAD `9e4887995264034964617eda25ba53747be07594` 上的未提交改动，9 个文件。指纹按 `git diff HEAD -- . ':!docs'`（含未跟踪文件）计算。作者为 Claude Opus 5.6。

## Round 1 — 2026-12-24

### 📋 任务评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审方法：独立冷会话，OpenCode gpt-6.2-sol（high）。没有发现扣减已计用量或重复入账。

#### 严重问题

- **TSC-T2-R1-F1（P2）来源占客户端绝大部分事实时，强制排序增加写事务内的重建成本。** 处置：CLOSED，Round 2。
- **TSC-T2-R1-F2（P2）第二写者的等待数值没有证明它真的遇到争用，索引对照也没有覆盖当前查询能利用的布局。** 处置：CLOSED，Round 2。
- **TSC-T2-R1-F3（P2）结算摘要对账漏掉归属转换最敏感的数据。** 处置：CLOSED，Round 2。
- **TSC-T2-R1-F4（P2）重写后的旧测试放宽了末轮会话标记断言。** 处置：CLOSED，Round 2。

#### 建议改进

- **TSC-T2-R1-F5（P3）615 秒是全语料的部分结果，不能当作没有失败的完整成功。** 处置：CLOSED，Round 2。

## Round 2 — 2026-12-24

### 📋 任务复评

📊 综合评分：9.3/10

Verdict: PASS

Completion gate: VERIFIED

评审方法：新的独立冷会话，Codex gpt-6.3-astra（medium），与作者不同 harness。候选指纹 `3f1a0347e5715c3870d5c54410aa66278da2175b`，开始与结束一致。

#### 严重问题

无。Round 1 的五项全部关闭，没有发现新的扣减、重复计入或对行序的依赖。

#### 建议改进

- **TSC-T2-R2-N1（P3）作者报告把等待计时的起点写成首次被拒之后。** 已改为首次发出预留语句之前，任务 4 按此实现。处置：CLOSED。
- **TSC-T2-R2-N2（P3）作者报告称三侧处理了相同的来源，而 615 秒那次没有留下来源名单。** 已改为只推算数量相同。处置：CLOSED。

#### 结论与依据

- 不新增索引，不占用核心迁移号。改写后的查询已按路径或事件键定位，对照没有显示额外索引的收益。装配时 `quota-stability` 因此取 46。
- 改动集中在归属证据、冲突查询、别名重指和重放事实读取。去掉的排序没有消费者依赖，评审者反转读出顺序后业务断言仍全部通过。
- 任务清单只列了迁移文件。实际改动在 `internal/store/{telemetry,telemetry_execution}.go` 与 `internal/usage/{codex_history,source_replay}.go`，原因是热点由查询写法造成，改写查询即可消除，不需要迁移。

#### 实际运行的命令与结果

经 `scripts/run-go-test.sh`，HOME 与状态目录为临时目录，计数为通过／失败／跳过，含子用例。

| 对象 | 结果 |
| --- | --- |
| 任务 1 命令、任务 2 首条命令 | 54/0/0、47/0/0 |
| `./internal/store` 整包 | 599/0/3 |
| `./internal/usage` 整包 | 1655/0/14 |
| `./internal/telemetry` 整包 | 74/0/0 |
| 定向竞态检查，store 与 usage（作者，同一指纹） | 20/0/0、8/0/0，没有 DATA RACE |
| `go vet` 三个包、`git diff --check` | 通过 |
| 变异 | 评审者 5/5、作者 11/11 击杀，都有 `--- FAIL`，无编译失败 |

没有新迁移，任务节里针对新库头的 Go、Swift 与 XCTest 步骤不适用。

#### 性能数字的限制

- 首次结算约由 183 秒降到 2 秒，各测 1 次，只作方向性结论。
- 完整重建由上万秒降到 615 秒，只测 1 次且为部分完成，v0.10.0 为 666 至 855 秒。装配后须用组合候选重测。
- 重复结算 140 轮配对的差异是 −1.9 毫秒，区间含 0。用户决定这一项不再优化。
- 第二写者等待没有正式数值，由任务 4 的驱动测量。
- 首次扫描仍比 v0.10.0 慢，另行修复，不在本任务内。
