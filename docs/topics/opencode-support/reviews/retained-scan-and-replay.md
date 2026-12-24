---
status: active
topic: opencode-support
subject: retained-scan-and-replay
---

# retained-scan-and-replay 任务评审

作者为 Claude `claude-opus-5-6`（high），同一线程完成实现与各轮修复。评审者为 Codex `gpt-6.3-astra`（high），第 1 至 3 轮为同一冷会话，第 6、7 轮为另一冷会话。分支 `t3/opencode-usage-design`。指纹算法为临时索引副本 `git add -N .` 后 `git diff HEAD -- . ':!docs' | git hash-object --stdin`。轮次编号沿用任务的累计轮数：第 4、5 轮是规则变更后的修复轮，没有独立评审结论，因此没有对应小节。

## Round 1 — 2026-12-23

- 候选：HEAD `66e5294c`，指纹 `734e88da10c7cc3254df2343177135e39046ab30`。
- 结论 FAIL，评分 6.5/10。三项 P1、一项 P2、一项 P3，全部发回作者修复。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

- 候选：指纹 `2a49520b315387e89f2cdba91cb3f3f688369bfb`。
- 结论 FAIL，评分 8.5/10。四项关闭，没有新发现。F4 残留：创建见证遇忙不释放，检查点延迟约 16 秒。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-24

- 候选：指纹 `14959afb26bd1c0adc5ac3b1ab3c96ad9476d719`。
- 结论 FAIL，评分 6.5/10。F4 关闭。新增 R3-F1（P1，非空新库被永久隔离）、R3-F2（P1，见证释放后失去重试资格）、R3-F3（大库容量上限）。
- 处置：用户于 2026-12-24 决定换库后的非空新库自动计入并按记录键去重，大库上限在本版修掉。来源准入规则据此改写，创建见证、WAL 连续性证明、跨谱系隔离、锚点和专用收尾一并删除；分段读取拆为任务 3a。作者按新规则重写候选。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 6 — 2026-12-24

- 候选：指纹 `c8ca185d9296063a35f87942837d49a15d2b6e01`，按新准入规则重写。
- 结论 FAIL，评分 84/100。四组指定验证、两个定向 vet 和三个独立正向探针通过；在合成库、真实登记与覆盖、替身账本的边界内，没有复现正常使用下的重复计、漏计或撤回。
- R6-F1（P1）：任务节当时要求的整成员写入口没有接上。R6-F2（P2）：非 Input 列的更正缺回归保护。另有两项 P3：从未知时间补水位缺用例；`CreatedMillis` 残留。
- R6-F1 的处置：设计执笔者裁定任务 3 以事实账本与历史归属替身，加真实登记、库存、覆盖和回滚事务验收，不等 T2 任务 6；真实持久记账首次由任务 3a 经 T2 任务 6a、6b 接入并验收，门槛为 `TestOpenCodeScanProductionLedger`。该裁定改了 `architecture.md` 与 `tasks.md`，独立文档复评通过，见两份文档评审记录的 Round 13。R6-F1 因验收边界修改而关闭，不是因为真实账本已接入。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 7 — 2026-12-24

### 范围与结论

- 候选：HEAD `c48958bf2d7256b8b34b8ffe8b35d0d74c2a0d15`，指纹 `1e7a22808f660953208539c4825910e2460e380c`，起止一致。6 个文件，增 2810 行、删 783 行。评审者独立重建了第 6 轮指纹，确认相对第 6 轮只有三个文件变化，扫描器和快照实现逐字未变。
- **结论 PASS，评分 98/100。** 第 6 轮四项全部关闭，没有新的阻塞发现。
- R6-F1 关闭：新任务节明确了替身边界，真实持久记账由 3a 的具名门槛承接。
- R6-F2 关闭：七个单字段更正用例各自核对完整值、更正次数与重放结果。
- 补水位关闭：消息与会话水位分别验证 0、200、300。清理关闭：`CreatedMillis` 删除干净。

### 这个 PASS 证明什么

任务 3 的 PASS 限于：整成员阶段的扫描准入、按记录键去重、消息修订与历史项目归属的决策，以及真实核心库中的登记、库存、覆盖和回滚事务。事实账本与历史项目归属用事务内的测试替身。

它不证明真实持久账本、历史项目持久化、当前投影或生产发布已经接线或验收。任务 3a 通过之前，不得宣称 OpenCode 用量可用或可发布。3a 必须经 T2 任务 6a、6b 的生产入口通过 `TestOpenCodeScanProductionLedger`，独立核对逐键五列、版本与两轴状态。

### 验证

命令一律为 `caffeinate -s -i scripts/run-go-test.sh -timeout 60m -p 1`，串行，一次一个包，临时 HOME 与状态目录，合成数据库。

| 参数 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCode'` | 37 | 0 | 0 |
| `./internal/scanruntime -run '^TestOpenCodeScan'` | 27 | 0 | 0 |
| `-race ./internal/ingest -run '^TestOpenCode'` | 37 | 0 | 0 |
| `-race ./internal/scanruntime -run '^TestOpenCodeScan'` | 27 | 0 | 0 |

以上是任务节点名的 L3 命令，全部由评审者在本候选上执行。没有数据竞争报告，没有时限失败。两个包的定向 vet 通过。作者另在同一候选上跑了整包：`./internal/ingest` 197/0/0，`./internal/scanruntime` 167/0/1，跳过的是与本任务无关的 `TestCompressedRolloutScale`。

变异 11 项全部击杀，含第 6 轮的 N7、N8、作者样本 4 项与评审者自拟 5 项，都有仓库用例的 `--- FAIL` 行，没有编译失败。

### 残余与限制

- 替身保存五列数值，不保存 Known、Null、Invalid 等状态，不能证明真实账本对未知值的处理；由 3a 验证。
- 作者状态审计表有两处措辞不精确：登记版本实际参与准入；导入时重排的是 `seq`，消息 ID 保留。不影响测试裁定，3a 改写该表时更正。
- `session_message.time_created` 仍在整成员投影里，未用作消费日期或更正顺序；3a 更换投影时再核对。
- 未跑全量、真实数据库或桌面联合验收。

Verdict: PASS
Completion gate: VERIFIED
