---
status: active
topic: claude-compact-usage
subject: model-call-discovery
---

# model-call-discovery 任务评审

## Round 1 — 2026-12-23

### 📋 任务评审

📊 综合评分 9/10

Verdict: PASS
Completion gate: VERIFIED

评审方法：独立冷会话，与作者不同的 harness。作者为 Claude Opus 5.6（medium），评审为 Codex gpt-6.3-astra（high）。候选为分支 `t3/claude-compact-usage-design` 在 HEAD `c9580c25abe0ce15e128f911caf6e5b017cba996` 上的未提交改动，指纹 `3136c1b78308748e0169212ba035b853353ef244`（`git diff HEAD -- . ':!docs'`，含 intent-to-add），10 个文件，+557/−11。评审开始与结束时指纹一致。

#### 🔴 必须修复的问题

无。本轮没有登记的发现。

#### 🟡 观察与后续约束

下面三条是任务 4 接通读取之前的中间状态，评审用隔离夹具实测得到。它们不在本任务范围内，交给任务 4、5 处理，T8 分支在任务 4 完成前不单独合入 `main`。

1. **未完成的伴随文件会留下错误种类的检查点**（O1）。任务 4 之前，用量扫描把伴随文件当普通日志读。实测结果：

   | 输入 | 用量覆盖 | 伴随文件检查点 |
   | --- | --- | --- |
   | 完整的一对记录，新库 | partial 1/2 | 无 |
   | 空文件 | complete 2/2 | 种类 transcript，修订 16，游标 0 |
   | 半行 | partial 1/2 | 种类 transcript，修订 16，游标 0 |
   | 完整的发送行加半行返回 | partial 1/2 | 种类 transcript，修订 16，游标 175 |
   | 随后补齐返回行 | partial 1/2 | 旧检查点仍在，游标 175 |

   这些检查点的 `format_id` 为空。T1 的 `FillUsageSourceIdentity` 只补空字段，补填之后种类仍是 transcript。任务 4 接入时要同时处理已有的错误种类、格式、修订和游标，不能只靠这个补填函数。
2. **完整的伴随文件让用量覆盖不完整**（O2）。普通扫描和 serving 扫描都返回 `completed`，同时报告 `source_format_unrecognized`，用量覆盖为 partial 1/2，第二轮仍报告。独立的 `usage.Service.Scan` 返回非空错误。同一夹具里普通日志始终只有一笔事件，第二轮新增为零，所以不会入账，也不影响普通日志的计数。不可读的伴随文件报 `source_permission_denied`，会话域不受影响。任务 4 要接通结构识别并处理旧的失败缓存，任务 5 要验证升级后的首次扫描不复用错误检查点。
3. **serving 进度与分域覆盖的计数口径不同**（O3）。只有伴随文件的夹具里，两种扫描的会话覆盖都是 complete 0/0，会话来源行为零；serving 进度为总数 1、跳过 1，普通扫描总数为 0。这符合现行的全清单进度约定，会话域没有因此等待。

#### 🟢 验收核对

| 验收项 | 结果 | 独立核验 |
| --- | --- | --- |
| 严格布局匹配 | PASS | 深度、目录名、后缀、其他客户端及错误位置均有用例 |
| 文件与链接规则 | PASS | 文件链接、目录链接、悬空链接、循环链接、目录及权限场景通过 |
| 消失与隐藏来源 | PASS | `PlanHidden` 保留格式，不可列目录继续保护历史来源 |
| 会话列表、搜索、分类 | PASS | 计划扫描、独立扫描、重建、搜索、来源表及会话树均有覆盖 |
| 分域覆盖 | PASS | 普通、serving 及仅伴随文件的夹具通过 |
| 协调器封口 | PASS | 混合清单下两个域都不能在普通来源未计划时提前封口 |
| 格式注册 | PASS | `claude_model_calls`、sidecar、仅 usage、修订 1、变化即整读 |
| 普通日志兼容 | PASS | Claude 默认格式及既有修订不变，普通日志计数不变 |

任务节文件清单之外有三处改动，评审判断都必要且范围最小：

- `internal/session/titles.go` 的 `InventoryFingerprint` 排除伴随文件，否则它的变化会触发无意义的会话重扫。
- `internal/scanruntime/serving.go` 的 `acceptDomainInventory` 过滤会话覆盖清单，否则会话覆盖会一直等一个不存在的检查点。
- `internal/ingest/adaptertest/contract_test.go` 把既有 sidecar 契约测试复用到正式格式上。

`internal/session/session.go` 的过滤放在不可读路径保护计算之后，不削弱原有保护。假设 H1 只部分成立：T1 的 `Registry.Discover` 只能过滤已带格式标识的入库行，所以由本任务按布局识别并打上格式标记。假设 H2 在接口层成立，现行用量扫描读取该标记要等任务 4 接线。格式 ID 按架构原文不带 `/v1` 后缀，T1 注册表不强制该后缀。

#### 实际运行的命令与结果

全部经 `scripts/run-go-test.sh -timeout 60m -p 1` 运行，HOME 与状态目录为临时目录。计数为顶层用例的通过/失败/跳过。

| 命令参数 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest ./internal/ingest/adaptertest` | 170 | 0 | 0 |
| `./internal/session -run 'Discover\|Index\|Scan'` | 54 | 0 | 0 |
| `./internal/session` | 254 | 0 | 0 |
| `./internal/scanruntime` | 141 | 0 | 1 |

唯一的跳过是 `TestCompressedRolloutScale`，缺少专用的合成规模夹具环境变量。没有固定时限失败。另有三个评审自建的 overlay 探针（发现、检查点转换、仅伴随文件）各 1 项通过，用于得到上面观察里的实测数据，不在仓库里。

`go vet ./internal/ingest ./internal/session ./internal/scanruntime`、`make vet`、`git diff --check HEAD` 均退出 0。任务节点名的三条 L2 命令都包含在内。

#### 变异

七个变异都在独立的普通源码副本上执行，各有明确的 `--- FAIL` 行，无编译失败。

| 编号 | 变异 | 失败用例 |
| --- | --- | --- |
| M1 | 放宽深度 | `TestClaudeModelCallsDiscoveryLayout` |
| M2 | 去掉两个目录名检查 | `TestClaudeModelCallsDiscoveryLayout` |
| M3 | 去掉会话来源过滤 | `TestScanAndIndexExcludeClaudeModelCalls` |
| M4 | 去掉覆盖清单过滤 | `TestSessionCoverageDoesNotAwaitClaudeModelCalls` |
| M5 | 协调器不跳过未服务的域 | `TestCoordinatorDoesNotWaitForAnUnservedDomain` |
| M6 | 去掉会话指纹过滤 | `TestScanAndIndexExcludeClaudeModelCalls` |
| M7 | 隐藏来源丢失格式 | `TestClaudeModelCallsMissingAndHiddenSources` |

#### 未验证

本轮没有使用真实语料，没有跑全仓测试，也没有验证最终的压缩调用入账行为。后者属于任务 4 到 6。
