---
status: active
topic: incremental-ingest
subject: logical-current-projection
---

# logical-current-projection 任务评审

候选是分支 `t3/incremental-ingest-logical-pages` 在 HEAD `83b3b4ba34ff2b6657fd5cbee2d4d8be70d6185e` 上的未提交改动：修改 `internal/store/logical_source_registry.go`，新增 `internal/store/opencode_current.go` 及其测试、`internal/usage/logical_current.go`、`logical_current_read.go` 及其测试，共 6 个文件。没有升 schema，没有文档改动。指纹按 `git diff HEAD -- . ':!docs'`（含未跟踪文件）计算。作者为 Claude Opus 5.6（medium）。两轮评审者都是 Antigravity `gemini-4-neon`（high），与作者不同 harness；Round 1 为独立冷会话，Round 2 在同一评审线程复评。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分：9/10

Verdict: PASS

Completion gate: NOT_VERIFIED

代码指纹 `e599af3c282dd98e8e467800c56ea3c633fa51fb`，开始与结束一致。结论为 PASS，三条 P3 按项目规则先修再关门禁。

#### 已核对

- 任务节点名的 9 个子用例、`Contract`、`Store`、`TestContainerHeldNeedsEveryToken` 与 `TestContainerCoverageLifecycle` 全部通过。
- 定稿切换：评审注入独立探针，在开始后、部分批次暂存后、暂存完成而发布前重启，以及四个入口取消、期间穿插历史写入、更正、无日期晋升与零记录活视图发布，都完整保留上次定稿，暂存不可见，已计用量不增不减。
- 确认缺席只凭完整名单，同事务留存全部已提交历史，含从未定稿的会话；错清单、已失效、换 epoch 都被拒绝。
- `InvalidateContainer` 只把已登记的 OpenCode 槽从定稿降为待处理，保留缺席、不可用、最后快照与当前头部证据，不影响其他客户端与任务 6、6a。
- 状态读口给出独立的待处理与不可用计数和逐列可比较合计；名册未知时计数为空、状态不为 current。

#### 对调用约束的答复

- 「名单枚举到接受清单之间不穿插历史写入」留给调用方，不在本任务的存储层拦截。接受之后已有严格拦截；枚举到接受之间在单写者与轮次周期下结构上无法穿插。调度侧不得在上一轮已准入而未结束或放弃时开始下一轮枚举。
- 历史页已提交而本轮历史清扫未完时，可以提交当前定稿。名单确认必须在已有谱系轮次的首次历史写入之前调用。

#### 建议改进

- **II-T6B-R1-F1（P3）已确认的超限被一次读取超时推翻。** 确认 `session_view_limit` 之后，低频复核若头部读取本身超时，状态降回待重试且退避缩短，造成抖动。处置：CLOSED，Round 2。
- **II-T6B-R1-F2（P3）换库后旧库的超限结论没有失效。** 名单确认只降级定稿，未清旧对象上的不可用状态。处置：CLOSED，Round 2。
- **II-T6B-R1-F3（P3）测试缺口。** 评审补充的 12 项变异中 5 项存活，生产逻辑无误，缺断言。处置：CLOSED，Round 2。
- 观察：幂等重发分支没有校验此前状态仍是定稿且来自同一对象，正常路径不可达。处置：作者一并采纳，Round 2 确认。

#### 验证

评审者执行：定向 39 通过；定向 race 通过，无数据竞争；独立探针 8 通过；`internal/store` 整包通过；`internal/usage` 整包 1,679 通过、7 跳过、0 失败。作者 53 项变异全部有 `--- FAIL` 行，无编译失败。

## Round 2 — 2026-12-26

### 📋 任务评审

📊 综合评分：9.8/10

Verdict: PASS

Completion gate: VERIFIED

代码指纹 `30bee83d33d2d09e9e06889adb67859b450fb6e2`，开始与结束一致，仍是原来的 6 个文件。

#### 发现关闭

- **II-T6B-R1-F1 CLOSED。** 超限确认后没读到头部的超时保持不可用与 30 分钟复检；带新头部的超时按新头部重判。附带变化是超限确认后的其他失败也统一为 30 分钟复检，评审判定合理：截短、换库、格式变化与用户显式重扫都会先清除超限并回到快速重试，不会拖慢真正该尽快重试的会话。
- **II-T6B-R1-F2 CLOSED。** 换库后第一次确认名单时，旧库上确认的超限变回待处理并清空重试记录；同库与新库上新确认的超限不受影响。
- **II-T6B-R1-F3 CLOSED。** 评审用自己的脚本重跑 Round 1 的 12 项与新增 4 项，16 项全部击杀，无编译失败。
- 观察项 CLOSED。幂等重发要求会话当前仍是定稿且来自同一对象；崩溃或重启后重发同一暂存仍成功，降级后或换库后重发旧暂存返回冲突且不改状态。

没有新增发现。

#### 给后续任务的约束

- 没读到头部的超时，头部必须传空串，不能填旧值。
- 重发已不是当前状态的暂存，或换库后重发旧暂存，得到当前冲突错误。该错误包装了覆盖冲突错误；`serving-batches` 的调度现在会据此把整个容器标为失败，接入时须在当前投影内部重读重开，或区分单会话冲突与整容器冲突。
- `serving-batches` 的调度在空历史清单时先结束历史清扫再调度当前单元；接入名单确认时须放在首次历史写入与空扫结束之前。

#### 验证

评审者执行：定向 39 通过；Round 1 探针 8 通过；定向 race 39 通过，无数据竞争；16 项独立变异全部击杀。

任务节点名的三条命令在最终候选上另行执行，首尾指纹一致、工作树未被改动：

| 命令 | 通过（顶层／含子用例） | 失败 | 跳过（顶层／含子用例） |
| --- | --- | --- | --- |
| 定向 `^TestLogicalCurrentProjection` | 2／37 | 0 | 0／0 |
| 定向加 race | 2／37 | 0 | 0／0 |
| `internal/usage` 与 `internal/store` 整包 | 859／2,245 | 0 | 3／10 |

10 个跳过都不在候选文件里：7 个是 `TestUsageAdapterConformance/Sidecar/*`，等 `claude-compact-usage` 接入后才运行，父用例显示通过不代表 Sidecar 已验证；1 个需要区分大小写的卷；2 个是只在子进程里运行的辅助用例。

未执行：整包 race、其他包、Swift 与真实语料。真实发布由 `opencode-support` 的任务 3a 验收。
